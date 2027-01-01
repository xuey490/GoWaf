package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	lua "github.com/yuin/gopher-lua"

	"gowaf/internal/store/model"
)

// runResult 单次脚本执行结果。
type runResult struct {
	logs []LogEntry
	err  error
	bans int
}

// errCapability 权限/能力不足错误（脚本可见，便于排查）。
type errCapability string

func (e errCapability) Error() string { return string(e) }

// validateScript 校验脚本语法与体积（加载期调用，不执行脚本）。
func validateScript(script string) error {
	if strings.TrimSpace(script) == "" {
		return errors.New("脚本为空")
	}
	if len(script) > 64*1024 {
		return errors.New("脚本过长（上限 64KB）")
	}
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	_, err := L.LoadString(script)
	return err
}

// newSandbox 创建受限 Lua 状态：只开 base/table/string/math，移除文件/加载/环境类函数。
// 参数 ctx：带超时的上下文，VM 在循环中检查取消（死循环会被中断）。
func newSandbox(ctx context.Context) *lua.LState {
	L := lua.NewState(lua.Options{
		SkipOpenLibs:    true,
		CallStackSize:   128,
		RegistrySize:    1024 * 8,
		RegistryMaxSize: 1024 * 32,
	})
	lua.OpenBase(L)
	lua.OpenTable(L)
	lua.OpenString(L)
	lua.OpenMath(L)
	for _, name := range []string{
		"dofile", "loadfile", "load", "loadstring", "require",
		"collectgarbage", "newproxy", "getfenv", "setfenv", "module",
	} {
		L.SetGlobal(name, lua.LNil)
	}
	// print 不写 stdout（避免污染日志），脚本统一用 waf.log。
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int { return 0 }))
	// string.rep 加长度上限，防止单条脚本一次分配巨量内存。
	if st, ok := L.GetGlobal("string").(*lua.LTable); ok {
		st.RawSetString("rep", L.NewFunction(func(L *lua.LState) int {
			s := L.CheckString(1)
			n := L.CheckInt(2)
			if n < 0 {
				n = 0
			}
			if n*len(s) > 4096 {
				L.Push(lua.LString(""))
				return 1
			}
			L.Push(lua.LString(strings.Repeat(s, n)))
			return 1
		}))
	}
	L.SetContext(ctx)
	return L
}

// runScript 在沙箱中执行插件脚本一次（过程式：设置 event 全局后运行脚本）。
func runScript(ctx context.Context, p *compiled, ev model.Event, deps Deps, kv *kvStore) runResult {
	var res runResult
	L := newSandbox(ctx)
	defer L.Close()

	var logs []LogEntry
	bans := 0
	registerWAF(L, p, deps, kv, &logs, &bans)
	setEventTable(L, ev)

	fn, err := L.LoadString(p.row.Script)
	if err != nil {
		res.err = fmt.Errorf("脚本语法错误: %w", err)
		return res
	}
	L.Push(fn)
	if err := L.PCall(0, lua.MultRet, nil); err != nil {
		res.err = fmt.Errorf("执行错误: %w", err)
	}
	res.logs = logs
	res.bans = bans
	return res
}

// setEventTable 把事件写入全局 event 表（字段名与 API JSON 风格一致）。
func setEventTable(L *lua.LState, ev model.Event) {
	t := L.NewTable()
	set := func(k string, v lua.LValue) { t.RawSetString(k, v) }
	set("ts", lua.LNumber(ev.TS))
	set("site", lua.LString(ev.Site))
	set("client_ip", lua.LString(ev.ClientIP))
	set("country", lua.LString(ev.Country))
	set("method", lua.LString(ev.Method))
	set("host", lua.LString(ev.Host))
	set("path", lua.LString(ev.Path))
	set("query", lua.LString(ev.Query))
	set("status", lua.LNumber(ev.Status))
	set("action", lua.LString(ev.Action))
	set("score", lua.LNumber(ev.Score))
	set("ua", lua.LString(ev.UA))
	set("referer", lua.LString(ev.Referer))
	set("req_id", lua.LString(ev.ReqID))
	set("latency_us", lua.LNumber(ev.LatencyUS))
	for _, kv := range []struct {
		key string
		raw string
	}{
		{"categories", ev.Categories},
		{"rule_ids", ev.RuleIDs},
	} {
		arr := L.NewTable()
		for i, s := range ParseEventCategories(kv.raw) {
			arr.RawSetInt(i+1, lua.LString(s))
		}
		set(kv.key, arr)
	}
	L.SetGlobal("event", t)
}

// registerWAF 注册 waf 能力表（log/ban/ban_site/unban/http_get/http_post/now）。
func registerWAF(L *lua.LState, p *compiled, deps Deps, kv *kvStore, logs *[]LogEntry, bans *int) {
	w := L.NewTable()

	w.RawSetString("log", L.NewFunction(func(L *lua.LState) int {
		level := strings.ToLower(strings.TrimSpace(L.OptString(1, "info")))
		msg := L.OptString(2, "")
		if level == "" {
			level = "info"
		}
		if len(msg) > 500 {
			msg = msg[:500]
		}
		*logs = append(*logs, LogEntry{Level: level, Message: msg})
		return 0
	}))

	w.RawSetString("now", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LNumber(time.Now().Unix()))
		return 1
	}))

	// json_escape(s)：把字符串转义为 JSON 字符串字面量内容（不含外层引号）。
	w.RawSetString("json_escape", L.NewFunction(func(L *lua.LState) int {
		b, _ := json.Marshal(L.OptString(1, ""))
		s := string(b)
		if len(s) >= 2 {
			s = s[1 : len(s)-1]
		}
		L.Push(lua.LString(s))
		return 1
	}))

	// 跨事件 KV（进程内、按插件隔离、带 TTL）：用于窗口计数/去重。
	w.RawSetString("kv_get", L.NewFunction(func(L *lua.LState) int {
		v, ok := kv.get(p.row.ID, L.CheckString(1))
		if !ok {
			L.Push(lua.LNil)
			return 1
		}
		L.Push(lua.LString(v))
		return 1
	}))
	w.RawSetString("kv_set", L.NewFunction(func(L *lua.LState) int {
		kv.set(p.row.ID, L.CheckString(1), L.OptString(2, ""), int64(L.OptInt(3, kvDefaultTTLSec)))
		L.Push(lua.LTrue)
		return 1
	}))
	w.RawSetString("kv_incr", L.NewFunction(func(L *lua.LState) int {
		n := kv.incr(p.row.ID, L.CheckString(1), int64(L.OptInt(2, kvDefaultTTLSec)))
		L.Push(lua.LNumber(n))
		return 1
	}))
	w.RawSetString("kv_del", L.NewFunction(func(L *lua.LState) int {
		kv.del(p.row.ID, L.CheckString(1))
		return 0
	}))

	// ban(ip, ttl_seconds, reason) → ok(bool), err(string|nil)
	doBan := func(L *lua.LState, ip, site string, ttl int64, reason string) int {
		if !p.perms[PermBan] {
			L.Push(lua.LFalse)
			L.Push(lua.LString("permission denied: 未授予 ban 权限"))
			return 2
		}
		if net.ParseIP(strings.TrimSpace(ip)) == nil {
			L.Push(lua.LFalse)
			L.Push(lua.LString("invalid ip"))
			return 2
		}
		if err := deps.Ban(strings.TrimSpace(ip), site, reason, ttl); err != nil {
			L.Push(lua.LFalse)
			L.Push(lua.LString(err.Error()))
			return 2
		}
		*bans++
		L.Push(lua.LTrue)
		L.Push(lua.LNil)
		return 2
	}
	w.RawSetString("ban", L.NewFunction(func(L *lua.LState) int {
		ip := L.CheckString(1)
		ttl := int64(L.OptInt(2, 3600))
		reason := L.OptString(3, "plugin ban")
		return doBan(L, ip, "", ttl, reason)
	}))
	w.RawSetString("ban_site", L.NewFunction(func(L *lua.LState) int {
		ip := L.CheckString(1)
		site := L.OptString(2, "")
		ttl := int64(L.OptInt(3, 3600))
		reason := L.OptString(4, "plugin ban")
		return doBan(L, ip, site, ttl, reason)
	}))
	w.RawSetString("unban", L.NewFunction(func(L *lua.LState) int {
		if !p.perms[PermBan] {
			L.Push(lua.LFalse)
			L.Push(lua.LString("permission denied: 未授予 ban 权限"))
			return 2
		}
		if deps.Unban == nil {
			L.Push(lua.LFalse)
			L.Push(lua.LString("unban 能力未装配"))
			return 2
		}
		if err := deps.Unban(L.CheckString(1)); err != nil {
			L.Push(lua.LFalse)
			L.Push(lua.LString(err.Error()))
			return 2
		}
		L.Push(lua.LTrue)
		L.Push(lua.LNil)
		return 2
	}))

	httpFn := func(method string) lua.LGFunction {
		return func(L *lua.LState) int {
			if !p.perms[PermHTTP] {
				L.Push(lua.LString(""))
				L.Push(lua.LNumber(0))
				L.Push(lua.LString("permission denied: 未授予 http 权限"))
				return 3
			}
			rawurl := L.CheckString(1)
			body := ""
			hidx := 2
			if method == http.MethodPost {
				body = L.OptString(2, "")
				hidx = 3
			}
			headers := map[string]string{}
			if L.GetTop() >= hidx {
				if tbl, ok := L.Get(hidx).(*lua.LTable); ok {
					tbl.ForEach(func(k, v lua.LValue) {
						headers[k.String()] = v.String()
					})
				}
			}
			out, status, err := doHTTP(method, rawurl, body, headers, p.hosts)
			L.Push(lua.LString(out))
			L.Push(lua.LNumber(status))
			if err != nil {
				L.Push(lua.LString(err.Error()))
			} else {
				L.Push(lua.LNil)
			}
			return 3
		}
	}
	w.RawSetString("http_get", L.NewFunction(httpFn(http.MethodGet)))
	w.RawSetString("http_post", L.NewFunction(httpFn(http.MethodPost)))

	L.SetGlobal("waf", w)
}

// doHTTP 发起受限出站请求：仅 http/https、主机必须在白名单、解析后的 IP 禁止私网/回环/链路本地。
func doHTTP(method, rawurl, body string, headers map[string]string, allowHosts []string) (string, int, error) {
	u, err := url.Parse(rawurl)
	if err != nil {
		return "", 0, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", 0, errors.New("仅支持 http/https")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || !hostAllowed(host, allowHosts) {
		return "", 0, fmt.Errorf("主机不在 http_hosts 白名单内: %s", host)
	}
	req, err := http.NewRequest(method, rawurl, strings.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DialContext:       safeDialContext,
			DisableKeepAlives: true,
		},
		// 不跟随重定向：避免 302 跳到白名单外主机绕过限制。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	return string(b), resp.StatusCode, nil
}

// safeDialContext 在建立连接时检查目标 IP（DNS 解析之后），阻断 SSRF 到内网。
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(network, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || blockedIP(ip) {
				return fmt.Errorf("目标地址被拦截（私网/回环/保留段）: %s", host)
			}
			return nil
		},
	}
	return d.DialContext(ctx, network, addr)
}

// blockedIP 判断是否属于禁止出站的地址段。
func blockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0:
			return true
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127: // CGNAT 100.64/10
			return true
		case v4[0] == 198 && (v4[1] == 18 || v4[1] == 19): // benchmark 198.18/15
			return true
		case v4[0] >= 240:
			return true
		}
	}
	return false
}

// hostAllowed 主机白名单匹配：精确匹配或 *.suffix（匹配自身与子域）。
func hostAllowed(host string, patterns []string) bool {
	host = strings.ToLower(host)
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			suffix := p[2:]
			if suffix == "" {
				continue
			}
			if host == suffix || strings.HasSuffix(host, "."+suffix) {
				return true
			}
			continue
		}
		if host == p {
			return true
		}
	}
	return false
}

// RunOnce 执行一次脚本（供管理 API 测试插件用，不写统计、不落库）。
func RunOnce(ctx context.Context, script, perms, httpHosts string, timeoutMS int, ev model.Event) ([]LogEntry, error) {
	if err := validateScript(script); err != nil {
		return nil, err
	}
	if timeoutMS < 50 || timeoutMS > MaxTimeoutMS {
		timeoutMS = DefaultTimeoutMS
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer cancel()
	p := &compiled{
		row:   model.Plugin{Script: script, Permissions: perms, HTTPHosts: httpHosts, TimeoutMS: timeoutMS},
		perms: parsePerms(perms),
		hosts: splitCSV(httpHosts),
	}
	// 测试场景没有真实封禁能力：Ban 回调返回能力未装配，避免误写封禁表。
	res := runScript(cctx, p, ev, Deps{}, newKV())
	return res.logs, res.err
}

// ValidateScript 导出给管理 API：校验脚本语法与体积。
func ValidateScript(script string) error { return validateScript(script) }

// ValidatePerms 校验权限串：只允许 log/ban/http，逗号分隔；返回规范化后的串。
func ValidatePerms(s string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for _, p := range splitCSV(strings.ToLower(s)) {
		switch p {
		case PermLog, PermBan, PermHTTP:
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		default:
			return "", fmt.Errorf("未知权限: %s（只允许 log/ban/http）", p)
		}
	}
	if len(out) == 0 {
		out = []string{PermLog}
	}
	return strings.Join(out, ","), nil
}

// ValidateHosts 校验 http_hosts：逗号分隔的主机名或 *.suffix，拒绝 URL/路径/空白。
func ValidateHosts(s string) (string, error) {
	var out []string
	for _, h := range splitCSV(s) {
		h = strings.ToLower(h)
		if strings.ContainsAny(h, "/ :?#") || h == "*" || h == "*." {
			return "", fmt.Errorf("非法主机模式: %s（只填主机名或 *.example.com）", h)
		}
		if strings.HasPrefix(h, "*.") && len(h) <= 2 {
			return "", fmt.Errorf("非法主机模式: %s", h)
		}
		out = append(out, h)
	}
	return strings.Join(out, ","), nil
}
