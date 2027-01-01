// 证书自动续期：到期检查 + 复用既有签发链路的重签。
//
// 设计边界（延续 acme.go 的取舍）：
//   - 只自动续「本进程 ACME 签发过」的证书：签发时写 issued.json 标记，
//     避免把管理员手工上传的第三方证书域名也拿去下单；
//   - 泛域名走 DNS-01，需要管理员手工加 TXT，不自动化，归入 ExpiringSoon；
//   - HTTP-01 复用数据面 80 端口的自动应答，续期与管理员手动下单同一条链路。
package acme

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// issuedFile 签发标记文件名（StateDir 下）：域名 -> 最近签发时间（Unix 毫秒）。
const issuedFile = "issued.json"

// 测试注入点：nil 时走真实 CreateOrder/ValidateOrder 链路，测试可替换为假实现。
var (
	createOrderHook   func(*Manager, []string, string, bool) (*Order, error)
	validateOrderHook func(*Manager, string) (*Order, error)
)

// CertRef 一张已部署证书的概要，由调用方从证书加载器枚举。
type CertRef struct {
	Domains  []string  // 证书覆盖域名（第一项为主域名，与 SAN 一致，小写）
	Path     string    // 证书目录（CertDir/<主域名>）
	NotAfter time.Time // 有效期止
}

// RenewOptions RenewDue 的入参。CertDir 供调用方自行枚举证书用（RenewDue
// 本身只消费 Certs，字段保留以稳定契约）。
type RenewOptions struct {
	RenewDays int       // 剩余有效期阈值（天）；<=0 按 30 天
	Certs     []CertRef // 当前已部署证书清单
	CertDir   string    // 证书目录（调用方枚举来源，透传保留）
}

// RenewFail 单个域名的续期失败记录。
type RenewFail struct {
	Domain string // 主域名
	Err    string // 失败原因
}

// RenewReport 一轮续期检查的结果汇总。
type RenewReport struct {
	Renewed      []string    // 本轮完成续期的主域名
	Failed       []RenewFail // 尝试续期但失败
	ExpiringSoon []string    // 阈值内到期但无法自动续（附原因），需管理员介入
}

// issuedPath 签发标记文件完整路径。
func (m *Manager) issuedPath() string {
	return filepath.Join(m.opts.StateDir, issuedFile)
}

// markIssued 签发成功后把域名写入标记文件（原子写：临时文件 + rename）。
// 参数 domains：本次签发的 SAN 列表。
func (m *Manager) markIssued(domains []string) {
	if m.opts.StateDir == "" || len(domains) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mm := m.readIssuedLocked()
	now := time.Now().UnixMilli()
	for _, d := range domains {
		mm[strings.ToLower(d)] = now
	}
	b, err := json.Marshal(mm)
	if err != nil {
		log.Printf("[acme] 序列化签发标记失败: %v", err)
		return
	}
	tmp := m.issuedPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("[acme] 写签发标记失败: %v", err)
		return
	}
	if err := os.Rename(tmp, m.issuedPath()); err != nil {
		log.Printf("[acme] 落签发标记失败: %v", err)
	}
}

// readIssuedLocked 读标记文件（调用方须持 m.mu；文件缺失返回空表）。
func (m *Manager) readIssuedLocked() map[string]int64 {
	mm := map[string]int64{}
	b, err := os.ReadFile(m.issuedPath())
	if err != nil {
		return mm
	}
	_ = json.Unmarshal(b, &mm)
	return mm
}

// isIssued 查询域名是否由本进程 ACME 签发过（标记文件存在该域名）。
func (m *Manager) isIssued(domain string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.readIssuedLocked()[strings.ToLower(domain)]
	return ok
}

// RenewDue 到期检查与自动重签。对每张证书依次判定：
// 未到期跳过 → 未配置 ACME / 泛域名 / 无签发标记 → ExpiringSoon；
// 其余走 CreateOrder→ValidateOrder 重签（HTTP-01，300 秒轮询预算同手动流程）。
// 参数 ctx：预留（内部轮询自带 300 秒预算）；参数 opt：阈值与证书清单。
// 返回 (RenewReport, error)：单域失败编码进 Failed/ExpiringSoon 清单，
// error 保留给未来整体性故障（当前恒为 nil）。
func (m *Manager) RenewDue(_ context.Context, opt RenewOptions) (RenewReport, error) {
	days := opt.RenewDays
	if days <= 0 {
		days = 30
	}
	deadline := time.Now().AddDate(0, 0, days)
	var rep RenewReport
	conf := Conf{}
	if m.opts.LoadConf != nil {
		conf = m.opts.LoadConf()
	}
	for _, cr := range opt.Certs {
		main := ""
		if len(cr.Domains) > 0 {
			main = strings.ToLower(cr.Domains[0])
		}
		if main == "" {
			continue
		}
		if cr.NotAfter.IsZero() || cr.NotAfter.After(deadline) {
			continue // 未到阈值，无需处理
		}
		needWildcard := false
		for _, d := range cr.Domains {
			if strings.HasPrefix(strings.ToLower(d), "*.") {
				needWildcard = true
			}
		}
		switch {
		case conf.Directory == "":
			rep.ExpiringSoon = append(rep.ExpiringSoon, main+": 未配置 ACME 目录")
			continue
		case needWildcard:
			rep.ExpiringSoon = append(rep.ExpiringSoon, main+": 泛域名需 DNS-01 手动续期")
			continue
		case !m.isIssued(main):
			rep.ExpiringSoon = append(rep.ExpiringSoon, main+": 非 ACME 签发（无签发标记）")
			continue
		}
		staging := conf.Directory == StagingDirectory
		var (
			o   *Order
			err error
		)
		if createOrderHook != nil {
			o, err = createOrderHook(m, cr.Domains, "http-01", staging)
		} else {
			o, err = m.CreateOrder(cr.Domains, "http-01", staging)
		}
		if err != nil {
			rep.Failed = append(rep.Failed, RenewFail{Domain: main, Err: err.Error()})
			continue
		}
		var o2 *Order
		if validateOrderHook != nil {
			o2, err = validateOrderHook(m, o.ID)
		} else {
			o2, err = m.ValidateOrder(o.ID)
		}
		if err != nil {
			rep.Failed = append(rep.Failed, RenewFail{Domain: main, Err: err.Error()})
			continue
		}
		if o2 != nil && o2.Status == "issued" {
			rep.Renewed = append(rep.Renewed, main)
		} else if o2 != nil {
			rep.Failed = append(rep.Failed, RenewFail{Domain: main, Err: o2.Message})
		} else {
			rep.Failed = append(rep.Failed, RenewFail{Domain: main, Err: "验证结果为空"})
		}
	}
	return rep, nil
}
