package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/proxy"
)

// MediaSOCKSTransport 只连接宿主提供的本地套接字。先校验并固定公网
// 目的 IP，再交给 SOCKS5 建连，TLS 主机名与证书校验仍由 HTTP 客户端处理。
func MediaSOCKSTransport(socket, username, password string) (*http.Transport, error) {
	dialer, err := proxy.SOCKS5("unix", socket, &proxy.Auth{User: username, Password: password}, nil)
	if err != nil {
		return nil, err
	}
	d, ok := dialer.(proxy.ContextDialer)
	if !ok {
		return nil, errors.New("备用下载线路不支持取消")
	}
	return &http.Transport{
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			host, port, err := net.SplitHostPort(address)
			if err != nil || port != "443" {
				return nil, errors.New("备用下载线路目标无效")
			}
			addresses, err := resolveOutboundHostWithPolicy(ctx, host, false)
			if err != nil {
				return nil, err
			}
			for _, ip := range addresses {
				if blockedCustomRelayIP(ip) {
					return nil, errors.New("备用下载线路禁止访问保留地址")
				}
			}
			return d.DialContext(ctx, network, net.JoinHostPort(addresses[0].String(), port))
		},
	}, nil
}
