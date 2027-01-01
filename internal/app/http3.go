// HTTP/3（QUIC）数据面支持：可选监听（server.listen_h3），复用 HTTPS 证书与同一
// 数据面 Handler（检测/限流/封禁等全部逻辑一致）。
//
// 边界说明：
//   - QUIC 强制 TLS1.3，必须 tls.enabled=true；
//   - 连接建立前无 TCP，JA4 指纹不覆盖 HTTP/3 连接（事件 ja4 字段为空）；
//   - 默认关闭；启用后 HTTPS 响应带 Alt-Svc 通告，客户端自动升级。
package app

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// newHTTP3Server 构造 HTTP/3 服务（不立即监听，由 Start 绑定 UDP 后 Serve）。
func newHTTP3Server(addr string, tlsCfg *tls.Config, h http.Handler) *http3.Server {
	return &http3.Server{
		Addr:      addr,
		TLSConfig: tlsCfg,
		Handler:   h,
		QUICConfig: &quic.Config{
			MaxIdleTimeout:  60 * time.Second,
			Allow0RTT:       false,
			EnableDatagrams: false,
		},
	}
}

// h3AltSvc 生成 Alt-Svc 头值（h3=":443"; ma=86400），端口取自监听地址。
func h3AltSvc(listenAddr string) string {
	port := "443"
	if _, p, err := net.SplitHostPort(listenAddr); err == nil && p != "" {
		port = p
	}
	return `h3=":` + port + `"; ma=86400`
}
