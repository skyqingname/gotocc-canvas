package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"yingce/backend/internal/outbound"
)

// 每次下载独占一个路由。每一跳重新选择出口，不能把对象存储的
// 备用线路扩大到上游鉴权、首次取址或后续跳转到的其他主机。
type mediaFallback struct {
	direct, backup http.RoundTripper
	host, taskID   string
	matched        bool
	useBackup      bool
}

type mediaFallbackConfig struct {
	ChannelID string `json:"channelId"`
	Host      string `json:"host"`
	Username  string `json:"username"`
	Password  string `json:"password"`
}

func (s *Service) loadMediaFallback(path string) (mediaFallbackConfig, error) {
	var config mediaFallbackConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	encoded := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(encoded, encryptedSettingPrefix) {
		return config, errors.New("备用下载线路配置未加密")
	}
	plain, err := s.decryptSettingSecret(encoded)
	if err != nil {
		return config, err
	}
	if json.Unmarshal([]byte(plain), &config) != nil || config.Host == "" || config.ChannelID == "" ||
		config.Username == "" || config.Password == "" {
		return config, errors.New("备用下载线路配置不完整")
	}
	return config, nil
}

func (s *Service) attachMediaFallback(ctx context.Context, client *http.Client, channel, proxyURL string) *mediaFallback {
	meta, _ := ctx.Value(providerAnalyticsKey{}).(providerAnalyticsContext)
	if channel == "" || meta.TaskID == "" || meta.RequestKind != "download" || proxyURL != "" ||
		(meta.ChannelID != "" && meta.ChannelID != channel) {
		return nil
	}
	dir := filepath.Join(s.dataDir, ".media-fallback")
	config, err := s.loadMediaFallback(filepath.Join(dir, "route.enc"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("作品下载备用线路配置不可用，继续原线路")
		}
		return nil
	}
	if config.ChannelID != channel {
		return nil
	}
	backup, err := outbound.MediaSOCKSTransport(filepath.Join(dir, "socks.sock"), config.Username, config.Password)
	if err != nil {
		slog.Warn("作品下载备用线路初始化失败，继续原线路")
		return nil
	}
	route := &mediaFallback{direct: client.Transport, backup: backup, host: config.Host, taskID: meta.TaskID}
	client.Transport = route
	return route
}

func (r *mediaFallback) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	r.matched = u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") &&
		strings.EqualFold(u.Hostname(), r.host)
	if r.matched && r.useBackup {
		return r.backup.RoundTrip(req)
	}
	return r.direct.RoundTrip(req)
}

// 每轮只允许一次直连转备用和一次回落。错误响应、限流和本地写入故障
// 不触发备用。备用出口遇到来源 IP 限制时，允许回原出口重新取址。
func (r *mediaFallback) switchAfter(err error, offset int64) bool {
	if !r.matched || r.backup == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var upstream providerHTTPError
	var network *net.OpError
	var timeout net.Error
	var local *os.PathError
	switch {
	case errors.As(err, &upstream):
		if !r.useBackup || (upstream.StatusCode != http.StatusForbidden && upstream.StatusCode != http.StatusUnauthorized) {
			return false
		}
	case errors.As(err, &local):
		return false
	case errors.Is(err, errMediaDownloadInterrupted), errors.Is(err, errMediaDownloadStalled),
		errors.As(err, &network), errors.As(err, &timeout) && timeout.Timeout():
	default:
		return false
	}
	if r.useBackup {
		r.backup = nil
	}
	r.useBackup = !r.useBackup
	slog.Info("作品下载切换线路", "taskId", r.taskID, "backup", r.useBackup, "offset", offset)
	return true
}
