package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// maxImageBytes 是下载图片的上限（与插件解码后上限一致）。
const maxImageBytes = 5 * 1024 * 1024

// downloadImage 下载图片并推断文件名与 MIME。
//
// 只允许 https；SSRF 校验复用 wpclient.ValidateSiteURL（allowPrivate 由调用方传入，
// 管理台热更新开关即时生效）；不跟随重定向，避免 SSRF 绕过。
func downloadImage(ctx context.Context, raw string, allowPrivate bool) ([]byte, string, string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := wpclient.ValidateSiteURL(raw, allowPrivate, nil)
	if err != nil {
		return nil, "", "", fmt.Errorf("download: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return nil, "", "", errors.New("下载图片必须使用 https")
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, "", "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(body) == 0 {
		return nil, "", "", errors.New("下载内容为空")
	}
	if len(body) > maxImageBytes {
		return nil, "", "", errors.New("图片超过 5 MiB 上限")
	}

	mime := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		mime = "image/jpeg" // 无法识别时按常见类型回退；插件仍会按白名单校验。
	}

	filename := filenameFromURL(parsed)
	if filename == "" {
		filename = "image"
	}
	if !strings.Contains(filename, ".") {
		filename += extensionForMime(mime)
	}
	return body, filename, mime, nil
}

func filenameFromURL(u *url.URL) string {
	base := path.Base(u.Path)
	if base == "/" || base == "." || base == "" {
		return ""
	}
	return base
}

func extensionForMime(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

// maxAudioBytes 是语音转写音频下载上限（25 MiB）。
const maxAudioBytes = 25 * 1024 * 1024

// downloadAudio 下载音频并推断文件名与 MIME；仅用于语音转写。
func downloadAudio(ctx context.Context, raw string, allowPrivate bool) ([]byte, string, string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := wpclient.ValidateSiteURL(raw, allowPrivate, nil)
	if err != nil {
		return nil, "", "", fmt.Errorf("download: %w", err)
	}
	client := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, "", "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAudioBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(body) == 0 {
		return nil, "", "", errors.New("下载内容为空")
	}
	if len(body) > maxAudioBytes {
		return nil, "", "", errors.New("音频超过 25 MiB 上限")
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	filename := filenameFromURL(parsed)
	if filename == "" {
		filename = "audio"
	}
	if !strings.Contains(filename, ".") {
		switch mime {
		case "audio/wav", "audio/x-wav":
			filename += ".wav"
		case "audio/mpeg":
			filename += ".mp3"
		case "audio/webm":
			filename += ".webm"
		case "audio/ogg":
			filename += ".ogg"
		default:
			filename += ".m4a"
		}
	}
	return body, filename, mime, nil
}

// maxUploadBytes 是媒体上传的下载上限（32 MiB，与插件上限一致）。
const maxUploadBytes = 32 * 1024 * 1024

// downloadMedia 下载任意媒体（图片/音频/视频/文档），按 Content-Type 推断 MIME。
func downloadMedia(ctx context.Context, raw string, allowPrivate bool) ([]byte, string, string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := wpclient.ValidateSiteURL(raw, allowPrivate, nil)
	if err != nil {
		return nil, "", "", fmt.Errorf("download: %w", err)
	}
	client := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, "", "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUploadBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(body) == 0 {
		return nil, "", "", errors.New("下载内容为空")
	}
	if len(body) > maxUploadBytes {
		return nil, "", "", errors.New("媒体超过 32 MiB 上限")
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if mime == "" {
		mime = http.DetectContentType(body)
	}
	filename := filenameFromURL(parsed)
	if filename == "" {
		filename = "media"
	}
	if !strings.Contains(filename, ".") {
		filename += extensionForMime(mime)
	}
	return body, filename, mime, nil
}
