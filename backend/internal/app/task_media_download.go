package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 只在收到新字节后立即重连。无进展、限流、连接失败都让出 worker，走原任务退避。
const mediaDownloadReconnects = 8

var (
	errMediaDownloadInterrupted = errors.New("结果下载中途断流")
	errMediaRangeMismatch       = errors.New("结果续传响应与原文件不一致")
)

// 暂存文件预分配到了 Total，不能把文件大小当成已经收到的字节数。
// 未完成文件只出现在加密检查点的 partial，不能作为 tempName 进入存储和结算。
type mediaDownloadPartial struct {
	Name        string `json:"name"`
	Offset      int64  `json:"offset"`
	Total       int64  `json:"total"`
	ETag        string `json:"etag"`
	ContentType string `json:"contentType"`
}

type mediaDownload struct {
	mediaDownloadPartial
	service *Service
	limit   int64
	file    *os.File
	mode    string
	mime    string
}

func strongMediaETag(tag string) bool {
	if len(tag) < 2 || len(tag) > 512 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return false
	}
	for i := 1; i < len(tag)-1; i++ {
		if tag[i] < 0x21 || tag[i] == '"' || tag[i] == 0x7f {
			return false
		}
	}
	return true
}

func (p mediaDownloadPartial) resumable() bool {
	return p.Offset > 0 && p.Offset < p.Total && strongMediaETag(p.ETag)
}

func (d *mediaDownload) reopen(p *mediaDownloadPartial) error {
	if p == nil {
		return nil
	}
	path := d.service.mediaTempPath(p.Name)
	info, err := os.Lstat(path)
	if path == "" || os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("下载断点不是普通文件")
	}
	if !p.resumable() || p.Total > d.limit || info.Size() != p.Total {
		return os.Remove(path)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	d.file, d.mediaDownloadPartial = file, *p
	_, err = file.Seek(p.Offset, io.SeekStart)
	return err
}

func (d *mediaDownload) discard() {
	if d.file != nil {
		_ = d.file.Close()
		_ = os.Remove(d.file.Name())
	}
	d.file, d.mediaDownloadPartial = nil, mediaDownloadPartial{}
}

func (s *Service) downloadTaskMedia(ctx context.Context, config providerConfig, url, mode string) (string, string, error) {
	name, mimeType, partial, err := s.downloadTaskMediaResumable(ctx, config, url, mode, nil)
	if partial != nil {
		_ = os.Remove(s.mediaTempPath(partial.Name))
	}
	return name, mimeType, err
}

func (s *Service) downloadTaskMediaResumable(ctx context.Context, config providerConfig, url, mode string, partial *mediaDownloadPartial) (string, string, *mediaDownloadPartial, error) {
	url, err := resolveProtocolMediaURL(config.BaseURL, url)
	if err != nil {
		return "", "", partial, err
	}
	policy, err := s.RuntimePolicy()
	if err != nil {
		return "", "", partial, err
	}
	ctx, cancel := context.WithTimeout(withProviderRequestKind(ctx, "download"), mediaDownloadMaxDuration)
	defer cancel()
	proxyURL := ""
	if metadata, ok := ctx.Value(providerAnalyticsKey{}).(providerAnalyticsContext); ok {
		proxyURL = metadata.ProxyURL
	}
	if strings.TrimSpace(proxyURL) == "" && strings.TrimSpace(config.ChannelID) != "" {
		if ch, err := s.repo.SystemChannel(config.ChannelID); err == nil {
			proxyURL = ch.ProxyURL
		}
	}
	d := &mediaDownload{service: s, mode: mode, limit: min(megabytes(policy.Resource.GeneratedFileMB), mediaStagingBudget)}
	defer d.discard()
	if err := d.reopen(partial); err != nil {
		return "", "", nil, err
	}
	client := providerRequestClient(mediaDownloadMaxDuration, proxyURL, "download")
	route := s.attachMediaFallback(ctx, client, config.ChannelID, proxyURL)
	// 渠道 307 到对象存储时仍由原客户端检查目标并清空跨域凭据。
	// 只重建下载器自己生成的范围头，不从渠道的自定义头复制任何字段。
	redirect := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if redirect == nil {
			return errors.New("下载重定向校验不可用")
		}
		if err := redirect(next, via); err != nil {
			return err
		}
		d.setHeaders(next)
		return nil
	}
	restarted := false
	for attempt := 0; ; attempt++ {
		before := d.Offset
		if route != nil {
			route.matched = false
		}
		err = d.fetch(ctx, client, config, url, proxyURL)
		if err == nil {
			return d.Name, d.mime, nil, nil
		}
		// 切换出口也计入本轮重连上限。没有可校验断点时必须从零开始。
		if route != nil && attempt < mediaDownloadReconnects && ctx.Err() == nil && route.switchAfter(err, d.Offset) {
			if !d.resumable() {
				d.discard()
			}
			continue
		}
		if errors.Is(err, errMediaRangeMismatch) {
			d.discard()
			if before > 0 && !restarted && ctx.Err() == nil {
				restarted = true
				continue
			}
		}
		if !d.resumable() || !retryableMediaRecovery(err) {
			return "", "", nil, err
		}
		if d.Offset > before && attempt < mediaDownloadReconnects && ctx.Err() == nil {
			continue
		}
		if closeErr := d.finishFile(); closeErr != nil {
			return "", "", nil, closeErr
		}
		saved := d.mediaDownloadPartial
		return "", "", &saved, err
	}
}

func (d *mediaDownload) complete() error {
	if err := d.file.Truncate(d.Offset); err != nil {
		return err
	}
	head := make([]byte, min(d.Offset, 512))
	if _, err := d.file.ReadAt(head, 0); err != nil {
		return err
	}
	d.mime = normalizedMediaMimeType(d.ContentType, head)
	if d.mode == "audio" && d.mime == "application/ogg" {
		d.mime = "audio/ogg"
	}
	if !strings.HasPrefix(d.mime, d.mode+"/") {
		return errors.New("上游返回的内容不是有效的" + d.mode + "媒体")
	}
	return d.finishFile()
}

func (d *mediaDownload) finishFile() error {
	if err := d.file.Sync(); err != nil {
		return err
	}
	if err := d.file.Close(); err != nil {
		return err
	}
	d.file = nil
	return nil
}

func (d *mediaDownload) setHeaders(req *http.Request) {
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Del("Range")
	req.Header.Del("If-Range")
	if d.resumable() {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", d.Offset))
		req.Header.Set("If-Range", d.ETag)
	}
}

func (d *mediaDownload) fetch(ctx context.Context, client *http.Client, config providerConfig, url, proxyURL string) (err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(mediaDownloadStallTimeout, func() { cancel(errMediaDownloadStalled) })
	defer stall.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	started, status := time.Now(), 0
	defer func() {
		logged := req.Clone(ctx)
		logged.URL.Path, logged.URL.RawPath, logged.URL.RawQuery, logged.URL.Fragment = "/task-media", "", "", ""
		logged.URL.User = nil
		var safeErr error
		if err != nil {
			safeErr = mediaDownloadLogError(err)
		}
		recordProviderRequest(logged, started, status, nil, safeErr)
	}()
	if _, err := ValidateOutboundURLWithProxy(url, proxyURL); err != nil {
		return err
	}
	if sameProviderOrigin(config.BaseURL, url) {
		applyProviderAuth(req, config)
		ApplyOutboundHeaders(req, config.Headers)
	}
	ApplyDefaultOutboundHeaders(req)
	d.setHeaders(req)
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return errMediaDownloadInterrupted
		}
		return mediaDownloadError(ctx, err)
	}
	defer response.Body.Close()
	status = response.StatusCode
	if err := d.acceptResponse(response); err != nil {
		return err
	}
	remaining := d.Total - d.Offset
	if d.Total < 0 {
		remaining = d.limit
	}
	// 可验证的断点允许更早换连接。未知长度或弱 ETag 仍给足原来的等待时间。
	idle := mediaDownloadStallTimeout
	if d.Total > 0 && strongMediaETag(d.ETag) {
		idle = min(idle, 30*time.Second)
	}
	stall.Reset(idle)
	n, err := io.Copy(d.file, io.LimitReader(mediaDownloadProgress{reader: response.Body, stall: stall, idle: idle}, remaining+1))
	stall.Stop()
	if n > remaining {
		return errors.New("生成文件超过大小限制")
	}
	d.Offset += n
	if err != nil {
		var local *os.PathError
		if errors.As(err, &local) || ctx.Err() != nil {
			return mediaDownloadError(ctx, err)
		}
		return fmt.Errorf("%w: %w", errMediaDownloadInterrupted, err)
	}
	if d.Total >= 0 && d.Offset != d.Total {
		return fmt.Errorf("%w: %w", errMediaDownloadInterrupted, io.ErrUnexpectedEOF)
	}
	if d.Offset == 0 {
		return errors.New("上游返回空作品")
	}
	return d.complete()
}

func (d *mediaDownload) acceptResponse(resp *http.Response) error {
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && d.resumable() {
		return errMediaRangeMismatch
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return providerHTTPError{StatusCode: resp.StatusCode, Status: resp.Status, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return errMediaRangeMismatch
	}
	if resp.StatusCode == http.StatusPartialContent {
		expected := fmt.Sprintf("bytes %d-%d/%d", d.Offset, d.Total-1, d.Total)
		if !d.resumable() || resp.Header.Get("ETag") != d.ETag || resp.Header.Get("Content-Range") != expected ||
			(resp.ContentLength >= 0 && resp.ContentLength != d.Total-d.Offset) {
			return errMediaRangeMismatch
		}
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return errMediaRangeMismatch
	}
	length := resp.ContentLength
	// 部分结果文件服务器在 200 中也返回范围，只接受覆盖整个文件的单一范围。
	if ranges := resp.Header.Values("Content-Range"); len(ranges) > 0 {
		_, size, _ := strings.Cut(ranges[0], "/")
		total, err := strconv.ParseInt(size, 10, 64)
		if len(ranges) != 1 || err != nil || total <= 0 || ranges[0] != fmt.Sprintf("bytes 0-%d/%d", total-1, total) ||
			(length >= 0 && length != total) {
			return errMediaRangeMismatch
		}
		length = total
	}
	if length > d.limit {
		return errors.New("生成文件超过大小限制")
	}
	// 服务器忽略 Range 或 If-Range 未命中，200 是一份全新文件，绝不拼到旧前缀后。
	d.discard()
	reserve := d.limit
	if length > 0 {
		reserve = length
	}
	file, err := d.service.newMediaTemp(reserve)
	if err != nil {
		return err
	}
	d.file = file
	d.Name = filepath.Base(file.Name())
	d.Total = length
	d.ContentType = resp.Header.Get("Content-Type")
	d.ETag = resp.Header.Get("ETag")
	return nil
}
