package rulesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"gowaf/internal/config"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// sampleSecLang 最小可编译的 SecLang 样例包（一条 SecRule）。
const sampleSecLang = "# rulesync test pack\nSecRule REQUEST_URI \"@contains /admin\" \"id:9001001,phase:1,deny,log\"\n"

// yamlV1 / yamlV2 YAML 规则包样例：v2 修改 rp-sqli、原样带过 rp-xss、新增 rp-traver。
const yamlV1 = `- id: rp-sqli
  name: 订阅SQLi规则
  category: sqli
  score: 60
  targets: [query, body]
  keywords: ["union select"]
  action: block
  priority: 50
- id: rp-xss
  name: 订阅XSS规则
  category: xss
  pattern: "<script>"
  enabled: 0
`

const yamlV2 = `- id: rp-sqli
  name: 订阅SQLi规则v2
  category: sqli
  score: 70
  keywords: ["union select", "sleep("]
- id: rp-xss
  name: 订阅XSS规则
  category: xss
  pattern: "<script>"
- id: rp-traver
  name: 订阅穿越规则
  category: traver
  pattern: "\\.\\./"
`

// testEnv 单测环境：临时库 + 最小 runtime（只用到 Store/Cfg/InvalidateCRS），
// ReloadAfterImport 替换为计数桩，避免单测做全量引擎重建。
type testEnv struct {
	rt      *runtime.Runtime
	st      *store.Store
	baseDir string
	reloads atomic.Int64
}

// newTestEnv 构建测试环境并注册清理：恢复注入点、关闭数据库。
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	base := t.TempDir()
	st, err := store.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	cfg := &config.Config{Storage: config.Storage{DSN: filepath.Join(base, "test.db")}}
	env := &testEnv{rt: &runtime.Runtime{Cfg: cfg, Store: st}, st: st, baseDir: base}
	old := ReloadAfterImport
	ReloadAfterImport = func(r *runtime.Runtime) error {
		env.reloads.Add(1)
		return nil
	}
	t.Cleanup(func() {
		ReloadAfterImport = old
		_ = st.Close()
	})
	return env
}

// serveContent 起 httptest.Server 返回固定内容；checkUA=true 时校验 UA 标识。
func serveContent(t *testing.T, content string, checkUA bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if checkUA && r.Header.Get("User-Agent") != UserAgent {
			http.Error(w, "bad ua", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// sha256Hex 计算内容的十六进制摘要。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// mustPack 建一条订阅记录。
func mustPack(t *testing.T, env *testEnv, p model.RulePack) model.RulePack {
	t.Helper()
	if err := env.st.Gorm().Create(&p).Error; err != nil {
		t.Fatalf("建订阅失败: %v", err)
	}
	return p
}

// reloadPack 重新读取订阅行，断言用。
func reloadPack(t *testing.T, env *testEnv, id uint) model.RulePack {
	t.Helper()
	var p model.RulePack
	if err := env.st.Gorm().First(&p, id).Error; err != nil {
		t.Fatalf("读订阅失败: %v", err)
	}
	return p
}

// countRows 统计表行数。
func countRows(t *testing.T, env *testEnv, table string, where string, args ...any) int64 {
	t.Helper()
	var n int64
	q := env.st.Gorm().Table(table)
	if where != "" {
		q = q.Where(where, args...)
	}
	if err := q.Count(&n).Error; err != nil {
		t.Fatalf("统计 %s 失败: %v", table, err)
	}
	return n
}

// TestSyncSeclangPackage 正常 seclang 包：下载→sha256 校验→导入落盘落库→Reload。
func TestSyncSeclangPackage(t *testing.T) {
	env := newTestEnv(t)
	srv := serveContent(t, sampleSecLang, true)
	pack := mustPack(t, env, model.RulePack{
		Name: "CRS Extras", SourceURL: srv.URL, SHA256: sha256Hex(sampleSecLang),
		Format: "seclang", Enabled: 1,
	})

	res, err := Sync(context.Background(), env.rt, pack.ID)
	if err != nil {
		t.Fatalf("Sync 返回错误: %v", err)
	}
	if !res.OK || res.Imported != 1 || res.Err != "" {
		t.Fatalf("结果不符: %+v", res)
	}
	if env.reloads.Load() != 1 {
		t.Fatalf("Reload 应触发 1 次, 实际 %d", env.reloads.Load())
	}

	// seclang_packages 落库：slug 由订阅名派生，重名更新不重复建
	if n := countRows(t, env, "seclang_packages", "slug = ?", "crs-extras"); n != 1 {
		t.Fatalf("seclang_packages 应有 1 行, 实际 %d", n)
	}
	var sp model.SeclangPackage
	if err := env.st.Gorm().Where("slug = ?", "crs-extras").First(&sp).Error; err != nil {
		t.Fatalf("读包失败: %v", err)
	}
	if sp.RuleCount != 1 || sp.Vendor != "rulesync" {
		t.Fatalf("包元信息不符: %+v", sp)
	}

	// 包内容落盘 data/seclang/<slug>.conf
	body, err := os.ReadFile(filepath.Join(env.baseDir, "seclang", "crs-extras.conf"))
	if err != nil {
		t.Fatalf("读包文件失败: %v", err)
	}
	if string(body) != sampleSecLang {
		t.Fatalf("包文件内容不符: %q", string(body))
	}

	// 订阅行回写 last_sync_at / 清 last_error
	p := reloadPack(t, env, pack.ID)
	if p.LastSyncAt == 0 || p.LastError != "" {
		t.Fatalf("订阅行状态不符: %+v", p)
	}
}

// TestSyncShaMismatchRejected sha256 不匹配：整包拒绝并写 last_error，不导入。
func TestSyncShaMismatchRejected(t *testing.T) {
	env := newTestEnv(t)
	srv := serveContent(t, sampleSecLang, false)
	pack := mustPack(t, env, model.RulePack{
		Name: "Bad Pack", SourceURL: srv.URL,
		SHA256: sha256Hex("totally-different-content"), Format: "seclang", Enabled: 1,
	})

	res, err := Sync(context.Background(), env.rt, pack.ID)
	if err != nil {
		t.Fatalf("包级失败不应返回 error: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "sha256") || res.Imported != 0 {
		t.Fatalf("结果不符: %+v", res)
	}
	if n := countRows(t, env, "seclang_packages", ""); n != 0 {
		t.Fatalf("不应导入 seclang_packages, 实际 %d 行", n)
	}
	if env.reloads.Load() != 0 {
		t.Fatalf("失败同步不应触发 Reload, 实际 %d", env.reloads.Load())
	}
	p := reloadPack(t, env, pack.ID)
	if !strings.Contains(p.LastError, "sha256") {
		t.Fatalf("last_error 应含 sha256: %q", p.LastError)
	}
}

// TestSyncNetworkFailWritesLastError 网络失败：写 last_error，不触发 Reload。
func TestSyncNetworkFailWritesLastError(t *testing.T) {
	env := newTestEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // 先起后关：拿到一个必然连接失败的地址

	pack := mustPack(t, env, model.RulePack{
		Name: "Dead Pack", SourceURL: url, Format: "yaml", Enabled: 1,
	})
	res, err := Sync(context.Background(), env.rt, pack.ID)
	if err != nil {
		t.Fatalf("包级失败不应返回 error: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "下载") {
		t.Fatalf("结果不符: %+v", res)
	}
	p := reloadPack(t, env, pack.ID)
	if !strings.Contains(p.LastError, "下载") {
		t.Fatalf("last_error 应含下载失败: %q", p.LastError)
	}
	if p.LastSyncAt != 0 {
		t.Fatalf("失败不应回写 last_sync_at: %d", p.LastSyncAt)
	}
}

// TestSyncIdempotentResync 幂等：同一 seclang 订阅重复同步只更新不重复建。
func TestSyncIdempotentResync(t *testing.T) {
	env := newTestEnv(t)
	srv := serveContent(t, sampleSecLang, false)
	pack := mustPack(t, env, model.RulePack{
		Name: "CRS Extras", SourceURL: srv.URL, SHA256: sha256Hex(sampleSecLang),
		Format: "seclang", Enabled: 1,
	})

	for i := 0; i < 2; i++ {
		res, err := Sync(context.Background(), env.rt, pack.ID)
		if err != nil || !res.OK || res.Imported != 1 {
			t.Fatalf("第 %d 次同步不符: %+v err=%v", i+1, res, err)
		}
	}
	if n := countRows(t, env, "seclang_packages", "slug = ?", "crs-extras"); n != 1 {
		t.Fatalf("重复同步后仍应只有 1 行, 实际 %d", n)
	}
	if env.reloads.Load() != 2 {
		t.Fatalf("每次成功同步都应 Reload, 实际 %d", env.reloads.Load())
	}
}

// TestSyncYAMLMerge yaml 合并导入：按 ID upsert、更新保留 enabled、新增生效。
func TestSyncYAMLMerge(t *testing.T) {
	env := newTestEnv(t)
	var content atomic.Value
	content.Store(yamlV1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content.Load().(string)))
	}))
	t.Cleanup(srv.Close)

	pack := mustPack(t, env, model.RulePack{
		Name: "Rule Feed", SourceURL: srv.URL, Format: "yaml", Enabled: 1,
	})

	// 第一轮：两条规则入库，enabled 尊重文件值（rp-xss=0）
	res, err := Sync(context.Background(), env.rt, pack.ID)
	if err != nil || !res.OK || res.Imported != 2 {
		t.Fatalf("第一轮同步不符: %+v err=%v", res, err)
	}

	// 模拟用户把 rp-xss 手动启用（merge 语义：后续同步不得回退该状态）
	if err := env.st.Gorm().Model(&model.Rule{}).Where("id = ?", "rp-xss").
		Update("enabled", 1).Error; err != nil {
		t.Fatalf("手动启用失败: %v", err)
	}

	// 第二轮：rp-sqli 改名改分、rp-xss 原样带过、rp-traver 新增
	content.Store(yamlV2)
	res, err = Sync(context.Background(), env.rt, pack.ID)
	if err != nil || !res.OK || res.Imported != 3 {
		t.Fatalf("第二轮同步不符: %+v err=%v", res, err)
	}

	if n := countRows(t, env, "rules", "source = ?", "imported"); n != 3 {
		t.Fatalf("rules 应有 3 条, 实际 %d", n)
	}
	var r model.Rule
	if err := env.st.Gorm().Where("id = ?", "rp-sqli").First(&r).Error; err != nil {
		t.Fatalf("读 rp-sqli 失败: %v", err)
	}
	if r.Name != "订阅SQLi规则v2" || r.Score != 70 {
		t.Fatalf("rp-sqli 应被更新: %+v", r)
	}
	// 用独立变量读 rp-xss：复用已带主键的 r 会让 GORM 追加主键条件查不到记录
	var rx model.Rule
	if err := env.st.Gorm().Where("id = ?", "rp-xss").First(&rx).Error; err != nil {
		t.Fatalf("读 rp-xss 失败: %v", err)
	}
	if rx.Enabled != 1 {
		t.Fatalf("merge 不得回退用户启停: %+v", rx)
	}
	if n := countRows(t, env, "rules", "id = ?", "rp-sqli"); n != 1 {
		t.Fatalf("重复同步不得产生重复规则, rp-sqli 实际 %d 行", n)
	}
}

// TestSyncParamsPackID SyncParams：packID 指定单包、缺省全部、非法值报错。
func TestSyncParamsPackID(t *testing.T) {
	env := newTestEnv(t)
	srvA := serveContent(t, sampleSecLang, false)
	srvB := serveContent(t, yamlV1, false)
	packA := mustPack(t, env, model.RulePack{
		Name: "Pack A", SourceURL: srvA.URL, SHA256: sha256Hex(sampleSecLang),
		Format: "seclang", Enabled: 1,
	})
	packB := mustPack(t, env, model.RulePack{
		Name: "Pack B", SourceURL: srvB.URL, Format: "yaml", Enabled: 1,
	})

	// JSON 解码形态 float64：只同步 packA
	if err := SyncParams(env.rt, map[string]any{"packID": float64(packA.ID)}); err != nil {
		t.Fatalf("SyncParams 失败: %v", err)
	}
	if p := reloadPack(t, env, packA.ID); p.LastSyncAt == 0 {
		t.Fatalf("packA 应已同步")
	}
	if p := reloadPack(t, env, packB.ID); p.LastSyncAt != 0 {
		t.Fatalf("packB 不应被同步")
	}

	// json.Number 与字符串形态
	if err := SyncParams(env.rt, map[string]any{"packID": json.Number("1")}); err != nil {
		t.Fatalf("json.Number 形态失败: %v", err)
	}
	if err := SyncParams(env.rt, map[string]any{"packID": "1"}); err != nil {
		t.Fatalf("字符串形态失败: %v", err)
	}

	// 缺省=全部启用包
	if err := SyncParams(env.rt, map[string]any{}); err != nil {
		t.Fatalf("缺省参数失败: %v", err)
	}
	if p := reloadPack(t, env, packB.ID); p.LastSyncAt == 0 {
		t.Fatalf("缺省时 packB 应已同步")
	}

	// 非法值报错
	if err := SyncParams(env.rt, map[string]any{"packID": "abc"}); err == nil {
		t.Fatalf("非法 packID 应报错")
	}
}

// TestTruncateErrMsg last_error 截断 512 字符。
func TestTruncateErrMsg(t *testing.T) {
	long := strings.Repeat("错", 600)
	if got := truncateErrMsg(long); len([]rune(got)) != 512 {
		t.Fatalf("应截断到 512 字符, 实际 %d", len([]rune(got)))
	}
	if got := truncateErrMsg("短"); got != "短" {
		t.Fatalf("短文本应原样保留: %q", got)
	}
}
