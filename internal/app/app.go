// Package app 负责应用的整体装配与生命周期管理。
//
// 启动时按依赖顺序构建存储、检测引擎、数据面代理、管理后台等组件并监听端口；
// 运行期维护事件落盘、威胁情报同步、规则命中刷库等后台循环；
// 退出时统一执行优雅关闭（停止接新请求 → 等事件落盘 → 关闭数据库）。
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gowaf/internal/acme"
	"gowaf/internal/admin"
	"gowaf/internal/admin/auth"
	"gowaf/internal/admin/handler"
	"gowaf/internal/admin/middleware"
	"gowaf/internal/ai"
	"gowaf/internal/config"
	"gowaf/internal/detectapi"
	"gowaf/internal/edge"
	"gowaf/internal/ja4"
	"gowaf/internal/metrics"
	"gowaf/internal/notify"
	"gowaf/internal/plugin"
	"gowaf/internal/proxy"
	"gowaf/internal/rulesync"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
	"gowaf/internal/tasks"

	"github.com/quic-go/quic-go/http3"
)

// App 是完整应用实例：持有全部核心组件与三个 HTTP 服务，统一负责启动与优雅关闭。
type App struct {
	cfg     *config.Config           // 全局配置：启动时加载，运行期只读
	store   *store.Store             // SQLite 存储层：站点/规则/事件等持久化数据
	rt      *runtime.Runtime         // 运行时：检测引擎与内存态站点/规则/名单
	certs   *proxy.CertManager       // 证书管理器：未启用 TLS 时为 nil
	authMgr *auth.Manager            // 管理后台的 JWT 认证管理器
	login   *middleware.LoginLimiter // 登录失败限流器：防止后台口令被爆破
	events  *store.EventWriter       // 拦截事件异步落盘器：带缓冲 channel，后台批量写库
	handler *handler.Server          // 管理后台业务处理器：含 SSE 实时推送
	tasks   *tasks.Runner            // 计划任务中心：备份、事件清理等定时任务
	aiSvc   *ai.Service              // AI 安全助手：评估/建议/异常候选后台协程
	plugins *plugin.Manager          // 运行时插件管理器：受限 Lua 脚本（事件落库后异步执行）

	httpSrv    *http.Server   // 数据面 HTTP 服务（明文）
	httpsSrv   *http.Server   // 数据面 HTTPS 服务：未启用 TLS 时为 nil
	adminSrv   *http.Server   // 控制面（管理后台）服务
	httpV6Srv  *http.Server   // 数据面 IPv6 HTTP 额外监听：未配置时为 nil
	httpsV6Srv *http.Server   // 数据面 IPv6 HTTPS 额外监听：未配置时为 nil
	h3Srv      *http3.Server  // 数据面 HTTP/3 (QUIC) 监听：未配置时为 nil
	h3Conn     net.PacketConn // HTTP/3 的 UDP 监听句柄
	detectSrv  *http.Server   // 独立检测引擎服务（server.detect_listen 配置时启用）

	mu       sync.Mutex    // 保护 closed 标志的互斥锁
	closed   bool          // 应用是否已（开始）关闭
	stopOnce sync.Once     // 保证 stopCh 只被关闭一次，使 Shutdown 可重复调用
	stopCh   chan struct{} // 停机信号：关闭后所有后台循环依次退出

	lastDropped int64 // 上次采样时的事件丢弃累计值，用于换算增量喂给监控指标
}

// New 构建应用实例：按依赖顺序装配各组件，但不监听任何端口（监听由 Start 负责）。
// 参数 cfg：已加载并校验通过的配置；version：程序版本号，用于展示与日志。
// 返回 (*App, error)：全部组件装配成功返回应用实例；任一组件初始化失败返回错误。
func New(cfg *config.Config, version string) (*App, error) {
	// 默认使用主库；演示模式切换到独立演示库，保证演示数据与生产数据隔离
	dsn := cfg.Storage.DSN
	if cfg.Demo.Enabled {
		dsn = cfg.Demo.DBPath
		log.Printf("[app] 演示模式：使用独立数据库 %s", dsn)
	}

	st, err := store.Open(dsn)
	if err != nil {
		return nil, err
	}

	if err := seed(cfg, st); err != nil {
		return nil, fmt.Errorf("初始化数据: %w", err)
	}

	var certs *proxy.CertManager
	if cfg.TLS.Enabled {
		certs, err = proxy.NewCertManager(cfg.TLS)
		if err != nil {
			return nil, fmt.Errorf("加载证书: %w", err)
		}
	}

	authMgr, err := auth.NewManager(cfg.Admin.JWTSecretFile, cfg.Admin.AccessTTL.Duration(), cfg.Admin.RefreshTTL.Duration())
	if err != nil {
		return nil, err
	}

	rt, err := runtime.New(cfg, st, certs, version)
	if err != nil {
		return nil, err
	}
	// 拦截事件异步落盘：缓冲 8192 条，每满 200 条或每隔 1 秒批量写入
	rt.Events = st.NewEventWriter(8192, 200, time.Second)

	// AI 安全助手（internal/ai）：主密钥不可用时返回降级实例，接口层给出未就绪提示
	aiSvc := ai.New(ai.Deps{Cfg: cfg, Store: st, RT: rt})

	// 运行时插件（internal/plugin）：首次启动写入示例（禁用态），事件落库后异步执行。
	// 插件是旁路增强：永不进入数据面热路径，队列满直接丢弃。
	if err := plugin.SeedExamples(st); err != nil {
		log.Printf("[app] 写入示例插件失败: %v", err)
	}
	pluginMgr := plugin.New(st, plugin.Deps{
		Ban:   func(ip, site, reason string, ttlSec int64) error { return pluginBan(st, rt, ip, site, reason, ttlSec) },
		Unban: func(ip string) error { return pluginUnban(st, rt, ip) },
	})
	pluginMgr.Start()
	if err := pluginMgr.Reload(); err != nil {
		log.Printf("[app] 加载插件失败: %v", err)
	}
	rt.OnEventRecorded = func(ev model.Event) {
		aiSvc.OfferEvent(ev)
		if rt.SettingBool(runtime.KeyPluginEnabled, true) {
			pluginMgr.Offer(ev)
		}
	}

	// 计划任务中心：内置任务种子 + 调度循环在 Start 里启动
	taskRunner := tasks.New(st, filepath.Join(cfg.BaseDir(), "backups"))
	if err := taskRunner.EnsureSeeded(); err != nil {
		return nil, fmt.Errorf("初始化计划任务: %w", err)
	}
	// 远程规则包订阅同步：tasks.sync_rulepacks 的执行体（nil 时任务按未装配跳过）
	tasks.RulePackSyncRunner = func(ctx context.Context, params map[string]any) error {
		return rulesync.SyncParams(rt, params)
	}

	// 首次重载：站点/规则/名单/设置全部进内存
	if err := rt.Reload(context.Background()); err != nil {
		return nil, fmt.Errorf("初始配置加载失败: %w", err)
	}

	// 混合站点（CF 橙云 + 本地灰云）最容易踩的坑：橙云站点没信任 CF 回源网段。
	// 这种错配不会报错，只会在运行期悄悄把 CF 节点 IP 当成访客 IP，
	// 所以必须在启动日志里喊出来，面板顶部也有一份同样的提示。
	for _, w := range rt.CDNWarnings() {
		log.Printf("[app] 配置风险 %s：%s", w.Code, w.Message)
	}

	login := middleware.NewLoginLimiter(cfg.Admin.LoginMaxFail, cfg.Admin.LoginLock.Duration())

	h := handler.New(handler.Deps{
		Cfg:          cfg,
		Store:        st,
		RT:           rt,
		Auth:         authMgr,
		LoginLimiter: login,
		Version:      version,
		Reload:       rt.Reload,
		Tasks:        taskRunner,
		AIFS:         aiSvc,
		Plugins:      pluginMgr,
	})

	// 拦截事件 → SSE 广播
	// 统一走 handler.MarshalEvent，保证推送帧与 /api/events 列表结构一致
	rt.OnEvent = func(e model.Event) {
		payload, err := h.MarshalEvent(e)
		if err == nil {
			h.Stream.Publish(payload)
		}
	}

	a := &App{
		cfg:     cfg,
		store:   st,
		rt:      rt,
		certs:   certs,
		authMgr: authMgr,
		login:   login,
		events:  rt.Events,
		handler: h,
		tasks:   taskRunner,
		aiSvc:   aiSvc,
		plugins: pluginMgr,
		stopCh:  make(chan struct{}),
	}

	// 数据面
	edgeHandler := edge.New(rt)
	// 全局在途请求上限（server.max_inflight）：包在数据面 Handler 最外层，
	// 四个数据面监听（HTTP/HTTPS/IPv6）共用同一份原子计数；控制面与检测
	// 引擎不受限。0=关闭，保持与升级前完全一致的行为。
	var dataPlaneHandler http.Handler = edgeHandler
	if cfg.Server.MaxInflight > 0 {
		dataPlaneHandler = maxInflightMiddleware(int64(cfg.Server.MaxInflight), edgeHandler)
	}
	// HTTP/3 可选：启用后 HTTPS 响应带 Alt-Svc 通告，客户端自动升级到 QUIC。
	if cfg.Server.ListenH3 != "" && cfg.TLS.Enabled {
		alt := h3AltSvc(cfg.Server.ListenH3)
		base := dataPlaneHandler
		dataPlaneHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS != nil {
				w.Header().Set("Alt-Svc", alt)
			}
			base.ServeHTTP(w, r)
		})
	}
	a.httpSrv = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           dataPlaneHandler,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout.Duration(),
		ReadTimeout:       cfg.Server.DataReadTimeout(),
		WriteTimeout:      cfg.Server.DataWriteTimeout(),
		IdleTimeout:       cfg.Server.IdleTimeout.Duration(),
		MaxHeaderBytes:    cfg.Server.MaxHeaderBytes,
	}
	if cfg.Server.ListenH3 != "" && cfg.TLS.Enabled && certs != nil {
		a.h3Srv = newHTTP3Server(cfg.Server.ListenH3, certs.HTTP3TLSConfig(), dataPlaneHandler)
	}

	newDataServer := func(addr string, tlsCfg *tls.Config) *http.Server {
		return &http.Server{
			Addr:              addr,
			Handler:           dataPlaneHandler,
			TLSConfig:         tlsCfg,
			ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout.Duration(),
			ReadTimeout:       cfg.Server.DataReadTimeout(),
			WriteTimeout:      cfg.Server.DataWriteTimeout(),
			IdleTimeout:       cfg.Server.IdleTimeout.Duration(),
			MaxHeaderBytes:    cfg.Server.MaxHeaderBytes,
		}
	}
	if cfg.TLS.Enabled {
		a.httpsSrv = newDataServer(cfg.Server.TLSListen, certs.TLSConfig())
	}
	// IPv6 额外监听：与 v4 共用同一个数据面 Handler，独立 http.Server 实例。
	if cfg.Server.ListenV6 != "" {
		a.httpV6Srv = newDataServer(cfg.Server.ListenV6, nil)
	}
	if cfg.TLS.Enabled && cfg.Server.TLSListenV6 != "" {
		a.httpsV6Srv = newDataServer(cfg.Server.TLSListenV6, certs.TLSConfig())
	}

	// 控制面
	adminRouter := admin.NewRouter(admin.Options{
		Cfg:     cfg,
		Store:   st,
		RT:      rt,
		Auth:    authMgr,
		Login:   login,
		Handler: h,
		Version: version,
	})
	a.adminSrv = &http.Server{
		Addr:              cfg.Server.AdminListen,
		Handler:           adminRouter,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // SSE 需要长连接
		IdleTimeout:       120 * time.Second,
	}

	// 独立检测引擎（可选）：外部网关经 /detect、/check 调用检测能力。
	if cfg.Server.DetectListen != "" {
		a.detectSrv = &http.Server{
			Addr:              cfg.Server.DetectListen,
			Handler:           detectapi.New(rt, cfg.Server.DetectToken),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    cfg.Server.MaxHeaderBytes,
		}
	}

	return a, nil
}

// seed 首次启动时初始化数据库种子数据：默认设置、内置规则、内置菜单、管理员账号与站点列表。
// 参数 cfg：当前配置；st：已打开的存储实例。
// 返回 error：种子写入失败返回错误；内置规则/菜单导入失败仅记录日志，不视为致命错误。
func seed(cfg *config.Config, st *store.Store) error {
	if err := st.SeedSettings(runtime.DefaultSettings(cfg)); err != nil {
		return err
	}
	if err := st.ImportBuiltinRules(cfg.Engine.RulesFile); err != nil {
		log.Printf("[app] 导入内置规则失败（可忽略）: %v", err)
	}
	// 内置菜单/按钮幂等导入：失败不阻断启动（控制台菜单可由迁移+种子下次补齐）
	if err := st.SeedBuiltinMenus(); err != nil {
		log.Printf("[app] 导入内置菜单失败（可忽略）: %v", err)
	}

	if cfg.Demo.Enabled {
		if err := st.SeedDemoUser(cfg.Demo.Username, cfg.Demo.Password); err != nil {
			return err
		}
		return st.SeedDemoData()
	}

	// 创建初始管理员；仅数据库中尚无 admin 时才返回新生成的随机口令
	pwd, err := st.SeedAdmin("admin")
	if err != nil {
		return err
	}
	// 口令非空表示本次新建：把随机口令写入文件供首次登录查看，避免只在日志里闪现
	if pwd != "" {
		path := filepath.Join(cfg.BaseDir(), "initial-password.txt")
		_ = os.MkdirAll(filepath.Dir(path), 0o750)
		if werr := os.WriteFile(path, []byte(pwd+"\n"), 0o600); werr == nil {
			log.Printf("[app] 已创建初始管理员 admin，口令写入 %s（登录后请删除该文件）", path)
		} else {
			log.Printf("[app] 初始管理员 admin 口令: %s（写入文件失败: %v）", pwd, werr)
		}
	}

	return st.SeedSites(cfg.Sites)
}

// Start 启动所有监听与后台任务：数据面 HTTP/HTTPS、控制面，以及各类后台维护循环。
// 返回 error：任一端口绑定失败或服务启动初期出错返回错误；全部就绪返回 nil。
func (a *App) Start() error {
	// 先同步绑定所有端口，再打日志、再提供服务。
	// 否则端口被占用时日志已经打出"监听 xxx"，实际却 bind 失败，排查时会被误导。
	httpLn, err := net.Listen("tcp", a.cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("数据面 HTTP: %w（端口被占用？可用 netstat -ano 查占用进程）", err)
	}

	closeAll := func() {
		_ = httpLn.Close()
	}

	var httpsLn net.Listener
	if a.httpsSrv != nil && a.certs != nil {
		httpsLn, err = net.Listen("tcp", a.cfg.Server.TLSListen)
		if err != nil {
			closeAll()
			return fmt.Errorf("数据面 HTTPS: %w", err)
		}
	}

	var httpV6Ln, httpsV6Ln net.Listener
	if a.httpV6Srv != nil {
		httpV6Ln, err = net.Listen("tcp", a.cfg.Server.ListenV6)
		if err != nil {
			closeAll()
			if httpsLn != nil {
				_ = httpsLn.Close()
			}
			return fmt.Errorf("数据面 IPv6 HTTP: %w", err)
		}
	}
	if a.httpsV6Srv != nil && a.certs != nil {
		httpsV6Ln, err = net.Listen("tcp", a.cfg.Server.TLSListenV6)
		if err != nil {
			closeAll()
			if httpsLn != nil {
				_ = httpsLn.Close()
			}
			if httpV6Ln != nil {
				_ = httpV6Ln.Close()
			}
			return fmt.Errorf("数据面 IPv6 HTTPS: %w", err)
		}
	}

	var h3Err error
	if a.h3Srv != nil {
		a.h3Conn, h3Err = net.ListenPacket("udp", a.cfg.Server.ListenH3)
		if h3Err != nil {
			closeAll()
			if httpsLn != nil {
				_ = httpsLn.Close()
			}
			if httpV6Ln != nil {
				_ = httpV6Ln.Close()
			}
			if httpsV6Ln != nil {
				_ = httpsV6Ln.Close()
			}
			return fmt.Errorf("数据面 HTTP/3: %w", h3Err)
		}
	}

	adminLn, err := net.Listen("tcp", a.cfg.Server.AdminListen)
	if err != nil {
		closeAll()
		if httpsLn != nil {
			_ = httpsLn.Close()
		}
		if httpV6Ln != nil {
			_ = httpV6Ln.Close()
		}
		if httpsV6Ln != nil {
			_ = httpsV6Ln.Close()
		}
		return fmt.Errorf("控制面: %w", err)
	}

	var detectLn net.Listener
	if a.detectSrv != nil {
		detectLn, err = net.Listen("tcp", a.cfg.Server.DetectListen)
		if err != nil {
			closeAll()
			_ = adminLn.Close()
			if httpsLn != nil {
				_ = httpsLn.Close()
			}
			if httpV6Ln != nil {
				_ = httpV6Ln.Close()
			}
			if httpsV6Ln != nil {
				_ = httpsV6Ln.Close()
			}
			return fmt.Errorf("独立检测引擎: %w", err)
		}
	}

	// 缓冲 6：与 HTTP/HTTPS/IPv6 HTTP/IPv6 HTTPS/控制面/检测引擎六个服务对应，
	// 保证出错 goroutine 发送不阻塞
	errCh := make(chan error, 6)

	go func() {
		log.Printf("[app] 数据面 HTTP 监听 %s", httpLn.Addr())
		if err := a.httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("数据面 HTTP: %w", err)
		}
	}()

	if httpsLn != nil {
		go func() {
			log.Printf("[app] 数据面 HTTPS 监听 %s（已加载 %d 张证书）",
				httpsLn.Addr(), a.certs.Count())
			a.httpsSrv.TLSConfig = a.certs.TLSConfig()
			// ja4.Wrap 在 ClientHello 进入 crypto/tls 前解析并登记指纹，
			// 数据面经 ja4.Lookup(r.RemoteAddr) 取回（事件库记录/黑名单拦截）。
			if err := a.httpsSrv.ServeTLS(ja4.Wrap(httpsLn), "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("数据面 HTTPS: %w", err)
			}
		}()
	}

	if httpV6Ln != nil {
		go func() {
			log.Printf("[app] 数据面 IPv6 HTTP 监听 %s", httpV6Ln.Addr())
			if err := a.httpV6Srv.Serve(httpV6Ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("数据面 IPv6 HTTP: %w", err)
			}
		}()
	}
	if httpsV6Ln != nil {
		go func() {
			log.Printf("[app] 数据面 IPv6 HTTPS 监听 %s（已加载 %d 张证书）",
				httpsV6Ln.Addr(), a.certs.Count())
			a.httpsV6Srv.TLSConfig = a.certs.TLSConfig()
			if err := a.httpsV6Srv.ServeTLS(ja4.Wrap(httpsV6Ln), "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("数据面 IPv6 HTTPS: %w", err)
			}
		}()
	}

	if a.h3Srv != nil && a.h3Conn != nil {
		go func() {
			log.Printf("[app] 数据面 HTTP/3 监听 %s (UDP)", a.h3Conn.LocalAddr())
			if err := a.h3Srv.Serve(a.h3Conn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("数据面 HTTP/3: %w", err)
			}
		}()
	}

	go func() {
		log.Printf("[app] 控制面监听 %s", adminLn.Addr())
		if err := a.adminSrv.Serve(adminLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("控制面: %w", err)
		}
	}()

	if detectLn != nil {
		go func() {
			log.Printf("[app] 独立检测引擎监听 %s（POST /detect · GET /check · GET /healthz）", detectLn.Addr())
			if err := a.detectSrv.Serve(detectLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("独立检测引擎: %w", err)
			}
		}()
	}

	go a.maintenance()
	go a.streamLoop()
	go a.tasks.Loop()
	a.aiSvc.Start() // AI 异常候选消费与观察期审查协程
	go a.intelLoop()
	go a.ruleHitsLoop()
	go a.upstreamHealthLoop()
	go a.nodeStatusLoop()
	// ACME 证书续期循环（契约 2.2）：12 小时一轮；stopCh 关闭时经 ctx 退出。
	renewCtx, renewCancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-a.stopCh:
			renewCancel()
		case <-renewCtx.Done():
		}
	}()
	go acmeRenewLoop(renewCtx, a.rt, a.certs)
	if a.rt.Notify != nil {
		a.rt.Notify.Start()
	}

	// 启动初期若收到错误立即返回；等 300ms 无报错即视为启动成功，
	// 之后的运行期错误由各服务 goroutine 写入 errCh（此处不再等待，否则 Start 会一直阻塞）。
	select {
	case err := <-errCh:
		return err
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// intelLoop 定时同步威胁情报：启动后先等 5 秒再首次拉取（避免与端口监听抢资源），之后每 3 小时刷新一次。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) intelLoop() {
	select {
	case <-a.stopCh:
		return
	case <-time.After(5 * time.Second):
	}
	a.rt.ReloadIntel(context.Background())

	ticker := time.NewTicker(3 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			a.rt.ReloadIntel(context.Background())
		}
	}
}

// ruleHitsLoop 定期把内存里的规则命中计数刷进库。
//
// 命中统计走在热路径上，不能每个请求写库；这里每 60 秒批量落一次，
// 面板上的「命中次数 / 最后命中时间」最多滞后一分钟，足够做规则取舍。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) ruleHitsLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			stats := a.rt.Engine.DrainHits()
			for _, st := range stats {
				a.rt.Store.Gorm().Exec(
					`UPDATE rules SET hits = hits + ?, last_hit_at = ? WHERE id = ?`,
					st.Count, st.LastMS, st.RuleID)
			}
			// 精准访问控制命中计数同样批量刷库，避免每个请求写一次 SQLite。
			pol := a.rt.PolicySet()
			for _, st := range pol.HitStats() {
				if st.Hits <= 0 {
					continue
				}
				a.rt.Store.Gorm().Exec(
					`UPDATE access_policies SET hit_count = hit_count + ?, last_hit_at = ? WHERE id = ?`,
					st.Hits, st.LastHit, st.ID)
				pol.ResetHits(st.ID, st.Hits)
			}
		}
	}
}

// upstreamHealthLoop 周期探测多上游健康状态，失败目标自动降权，恢复后自动回归。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) upstreamHealthLoop() {
	interval := a.rt.UpstreamHealthInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), interval)
			a.rt.Upstreams.CheckHealth(ctx)
			cancel()
		}
	}
}

// nodeStatusLoop 每分钟刷新节点在线状态：心跳超时即标记离线。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) nodeStatusLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			deadline := store.NowMS() - a.rt.NodeHeartbeatTTL().Milliseconds()
			a.rt.Store.Gorm().Model(&model.Node{}).
				Where("status = ? AND last_heartbeat > 0 AND last_heartbeat < ?", "online", deadline).
				Update("status", "offline")
		}
	}
}

// streamLoop 每秒向 SSE 订阅者推送一次实时汇总统计（请求量、拦截量等面板数据）。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) streamLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			a.handler.StreamStats()
		}
	}
}

// maintenance 周期维护循环：30 秒一轮的清理与指标采集、6 小时一次的证书热加载、每小时一次的低频维护。
// 无参数；stopCh 关闭时退出，无返回值。
func (a *App) maintenance() {
	cleanTicker := time.NewTicker(30 * time.Second) // 内存态清理：限流器、命中计数、封禁列表等
	defer cleanTicker.Stop()

	certTicker := time.NewTicker(6 * time.Hour) // 证书热加载：续期脚本更新证书目录后无需重启
	defer certTicker.Stop()

	hourTicker := time.NewTicker(time.Hour) // 每小时低频任务：见 hourly
	defer hourTicker.Stop()

	for {
		select {
		case <-a.stopCh:
			return
		case <-cleanTicker.C:
			now := store.NowMS()
			for _, l := range a.rt.SiteLimiters() {
				l.Cleanup(now)
			}
			// 命中计数至少要留满两个统计窗口，否则窗口还没走完就被清掉，
			// 「N 分钟内 M 次」会永远凑不齐（窗口最长可被改成 24 小时）。
			hitIdle := int64(10 * 60 * 1000)
			if w := a.rt.SettingInt(runtime.KeyBanWindow, int(a.rt.Cfg.Guard.BanWindow.Duration()/time.Second)); w > 0 {
				if d := int64(w) * 1000 * 2; d > hitIdle {
					hitIdle = d
				}
			}
			a.rt.Hits.Cleanup(now, hitIdle)
			a.rt.Bans.Cleanup(now)
			a.rt.Bot.Cleanup(time.Now())
			a.rt.Cache.Cleanup(time.Now())
			a.login.Cleanup()
			metrics.BannedGauge.Set(float64(a.rt.Bans.Size()))
			// 自定义 CC 规则的窗口计数：窗口上限 1 天，按 2 倍窗口清理
			//（48 小时内没有新命中的计数桶才会被逐出）。
			a.rt.PolicyHits.Cleanup(now, 48*3600*1000)
			// 防重放 nonce 表与验证码答错计数：固定短窗口，清理阈值放宽一倍
			a.rt.Replay.Cleanup(now)
			a.rt.CaptchaCleanup(now)

			// Dropped 是累计值，这里换算成增量再喂给 Counter
			if dropped := a.events.Dropped(); dropped > a.lastDropped {
				metrics.EventDropped.Add(float64(dropped - a.lastDropped))
				a.lastDropped = dropped
			}
			// 日志外发的发送/丢弃计数同步进指标
			if ship := a.rt.Shipper.Load(); ship != nil {
				metrics.LogShipSent.Add(float64(ship.Sent()))
				metrics.LogShipDropped.Add(float64(ship.Dropped()))
			}

		case <-certTicker.C:
			if a.certs != nil {
				if err := a.certs.Reload(); err != nil {
					log.Printf("[app] 证书热加载失败（保留旧证书）: %v", err)
				}
			}

		case <-hourTicker.C:
			a.hourly()
		}
	}
}

// hourly 每小时执行一次的低频维护：演示模式在每天 04:00 重置演示库，并吊销已过期的刷新令牌。
// 无参数；无返回值，内部错误仅记录日志。
func (a *App) hourly() {
	now := time.Now()

	// 演示模式：每天 04:00 重置演示数据
	if a.cfg.Demo.Enabled && now.Hour() == 4 && now.Minute() < 5 {
		if err := a.store.ResetDemo(); err != nil {
			log.Printf("[app] 重置演示数据失败: %v", err)
		} else {
			log.Printf("[app] 演示数据已重置")
		}
	}

	// 事件保留已交由计划任务 clean_events 按面板配置执行（internal/tasks），
	// 这里不再固定清理——保留天数与执行间隔都可在面板调整。

	// 吊销过期刷新令牌
	a.store.Gorm().Exec(`DELETE FROM sys_refresh_tokens WHERE expires_at < ?`, store.NowMS())
}

// Shutdown 优雅退出：按「停止接新请求 → 等事件落盘 → 关闭数据库」的顺序收尾。
// 参数 ctx：控制各 HTTP 服务等待在途请求完成的超时，超时后未完成的连接被中断。
// 返回 error：各阶段产生的错误合并返回；全部顺利返回 nil。重复调用安全（stopOnce 保证收尾逻辑只执行一次）。
func (a *App) Shutdown(ctx context.Context) error {
	// 先广播停机信号：maintenance/streamLoop/intelLoop/ruleHitsLoop 等后台循环随之退出
	a.stopOnce.Do(func() { close(a.stopCh) })
	a.tasks.Stop()
	a.aiSvc.Stop() // 等 AI 后台协程退出后再关库
	if a.plugins != nil {
		a.plugins.Stop()
	}
	// 通知器先停：它持有独立的发送协程，关库前必须收干净
	if a.rt.Notify != nil {
		a.rt.Notify.Stop()
	}

	// 依次关闭三个服务（先数据面后控制面）：Shutdown 停止接收新连接并等待在途请求处理完
	var errs []error
	if a.httpsSrv != nil {
		if err := a.httpsSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if a.httpsV6Srv != nil {
		if err := a.httpsV6Srv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := a.httpSrv.Shutdown(ctx); err != nil {
		errs = append(errs, err)
	}
	if a.httpV6Srv != nil {
		if err := a.httpV6Srv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := a.adminSrv.Shutdown(ctx); err != nil {
		errs = append(errs, err)
	}
	if a.detectSrv != nil {
		if err := a.detectSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if a.h3Srv != nil {
		_ = a.h3Srv.Close()
	}
	// 先把 channel 里剩余事件写完，再关库
	if a.events != nil {
		a.events.Close()
	}
	// 日志外发器：耗尽队列剩余事件再退出（最多等 3 秒）
	if s := a.rt.Shipper.Swap(nil); s != nil {
		s.Close()
	}
	if err := a.store.Close(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// maxInflightMiddleware 全局在途请求上限中间件：原子计数当前在途请求数，
// 超过上限直接返回 503（Retry-After: 5），用简洁内置文案——此时后端与
// 检测引擎都已是瓶颈，再拼 HTML 页面只会放大压力。计数在请求入口 +1、
// 返回前 -1（defer 保证 panic 路径也不泄漏）。
// 参数 max：在途请求上限；参数 next：数据面 Handler。
// 返回 http.Handler：包装后的处理器。
func maxInflightMiddleware(max int64, next http.Handler) http.Handler {
	var inflight int64 // 当前在途请求数（原子读写，多监听共享一份）
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt64(&inflight, 1)
		defer atomic.AddInt64(&inflight, -1)
		if max > 0 && n > max {
			w.Header().Set("Retry-After", "5")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "服务繁忙，请稍后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// acmeRenewLoop 证书续期循环（契约 2.2）：每 12 小时枚举一次证书清单，把
// 「到期剩余 ≤30 天」的证书交给 ACME 管理器续期；续期报告（续期成功/失败/
// 到期临近未续）非空时经正式告警通道 rt.Notify 发送一条通知——Notifier.Send
// 走聚合+后台发送并落 notify_logs，是真实告警路径（SendTest 仅控制台测试
// 按钮使用）。ACME 未装配（nil，如未启用或测试环境）时安全空转：保留 tick
// 但不做任何事。
// 参数 ctx：退出信号（stopCh 关闭时取消）；参数 rt：运行时；
// 参数 certs：证书管理器（未启用 TLS 时为 nil）。
// 无返回值。
func acmeRenewLoop(ctx context.Context, rt *runtime.Runtime, certs *proxy.CertManager) {
	ticker := time.NewTicker(12 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			acmeRenewOnce(ctx, rt, certs)
		}
	}
}

// acmeRenewOnce 执行一轮续期检查：枚举证书（CertManager 未提供清单访问器，
// 按既有目录布局扫盘拼装 CertRef），调用 rt.ACME.RenewDue；报告非空时打
// 日志并经 rt.Notify 发一条告警通知（真实发送路径，落 notify_logs）。
// 参数 ctx：网络与签发操作共用的上下文；参数 rt：运行时；参数 certs：证书管理器。
// 无返回值；任何一步失败只记日志，绝不影响数据面。
func acmeRenewOnce(ctx context.Context, rt *runtime.Runtime, certs *proxy.CertManager) {
	if rt == nil || rt.ACME == nil {
		return // ACME 未启用：安全空转
	}
	certDir := rt.Cfg.TLS.CertDir
	if certs == nil && certDir == "" {
		return // 没有任何证书来源（未启用 TLS）：无事可续
	}
	report, err := rt.ACME.RenewDue(ctx, acme.RenewOptions{
		RenewDays: 30,
		Certs:     scanCertRefs(rt.Cfg.TLS),
		CertDir:   certDir,
	})
	if err != nil {
		log.Printf("[app] 证书续期检查失败: %v", err)
		return
	}
	if len(report.Renewed) == 0 && len(report.Failed) == 0 && len(report.ExpiringSoon) == 0 {
		return // 本轮没有需要关注的变化：不发通知，避免刷屏
	}
	summary := buildRenewSummary(report)
	log.Printf("[app] 证书续期报告: %s", summary)
	if rt.Notify != nil {
		rt.Notify.Send(notify.Event{
			Source: "acme",
			Reason: "证书续期报告：" + summary,
			At:     time.Now(),
		})
	}
}

// scanCertRefs 枚举可续期的证书引用。CertManager 只有 Count() 没有清单
// 访问器，这里按既有目录布局（子目录名=域名，内含 fullchain.pem +
// privkey.pem）直接扫盘，另加配置文件显式声明的证书对；单张证书解析失败
// 只跳过并记日志，不中断整轮枚举。
// 参数 cfg：TLS 配置（证书目录与显式证书对）。
// 返回 []acme.CertRef：证书引用列表（域名小写、NotAfter 取叶子证书）。
func scanCertRefs(cfg config.TLS) []acme.CertRef {
	var out []acme.CertRef
	add := func(path string, pemBytes []byte) {
		leaf, err := proxy.ParsePEMCertificate(pemBytes)
		if err != nil {
			log.Printf("[app] 跳过无法解析的证书 %s: %v", path, err)
			return
		}
		domains := append([]string{}, leaf.DNSNames...)
		if cn := leaf.Subject.CommonName; cn != "" {
			domains = append(domains, cn)
		}
		if len(domains) == 0 {
			return // 无域名证书无从发起 ACME 订单，跳过
		}
		for i := range domains {
			domains[i] = strings.ToLower(domains[i])
		}
		out = append(out, acme.CertRef{Domains: domains, Path: path, NotAfter: leaf.NotAfter})
	}
	if cfg.CertDir != "" {
		entries, err := os.ReadDir(cfg.CertDir)
		if err != nil {
			log.Printf("[app] 读取证书目录 %s 失败: %v", cfg.CertDir, err)
		} else {
			for _, e := range entries {
				if !e.IsDir() {
					continue // 只认子目录，与 CertManager 的加载布局一致
				}
				full := filepath.Join(cfg.CertDir, e.Name(), "fullchain.pem")
				if data, err := os.ReadFile(full); err == nil {
					add(full, data)
				}
			}
		}
	}
	for _, pair := range cfg.Certs {
		if data, err := os.ReadFile(pair.Cert); err == nil {
			add(pair.Cert, data)
		}
	}
	return out
}

// buildRenewSummary 把续期报告压成一行人类可读摘要：续期成功 / 续期失败
// （含原因）/ 到期临近未续三段，空段跳过。
// 参数 rep：本轮续期报告。
// 返回 string：摘要文本；三段全空返回空串。
func buildRenewSummary(rep acme.RenewReport) string {
	var parts []string
	if len(rep.Renewed) > 0 {
		parts = append(parts, "续期成功: "+strings.Join(rep.Renewed, ", "))
	}
	if len(rep.Failed) > 0 {
		fs := make([]string, 0, len(rep.Failed))
		for _, f := range rep.Failed {
			fs = append(fs, f.Domain+"("+f.Err+")")
		}
		parts = append(parts, "续期失败: "+strings.Join(fs, ", "))
	}
	if len(rep.ExpiringSoon) > 0 {
		parts = append(parts, "到期临近未续: "+strings.Join(rep.ExpiringSoon, ", "))
	}
	return strings.Join(parts, "；")
}

// pluginBan 插件发起的封禁：白名单复查 → 落库 → 内存封禁表立即生效。
// site 为空表示全局封禁；ttlSec<=0 表示永久。
func pluginBan(st *store.Store, rt *runtime.Runtime, ip, site, reason string, ttlSec int64) error {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return fmt.Errorf("非法 IP: %s", ip)
	}
	if rt.IPList().IsWhitelisted(addr, site) || rt.IPList().IsWhitelistedAnywhere(addr) {
		return fmt.Errorf("IP 在白名单中，拒绝封禁")
	}
	scope := "global"
	if site != "" {
		scope = "site"
	}
	now := store.NowMS()
	expires := int64(0)
	if ttlSec > 0 {
		expires = now + ttlSec*1000
	}
	if len(reason) > 255 {
		reason = reason[:255]
	}
	row := model.Ban{IP: ip, Reason: reason, Source: "plugin", Scope: scope, Site: site,
		HitCount: 1, CreatedAt: now, ExpiresAt: expires}
	if err := st.Gorm().Create(&row).Error; err != nil {
		return err
	}
	rt.Bans.Ban(ip, site, expires)
	metrics.BannedGauge.Set(float64(rt.Bans.Size()))
	return nil
}

// pluginUnban 插件解封：释放该 IP 未释放的封禁记录并移除内存封禁。
func pluginUnban(st *store.Store, rt *runtime.Runtime, ip string) error {
	if _, err := netip.ParseAddr(strings.TrimSpace(ip)); err != nil {
		return fmt.Errorf("非法 IP: %s", ip)
	}
	if err := st.Gorm().Model(&model.Ban{}).Where("ip = ? AND released_at = 0", ip).
		Update("released_at", store.NowMS()).Error; err != nil {
		return err
	}
	rt.Bans.Unban(ip, "")
	return nil
}
