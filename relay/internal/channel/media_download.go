package channel

import (
	"context"
	"crypto/aes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// cdnBase 是 iLink 媒体 CDN 基址（docs/protocol 默认值）。
const cdnBase = "https://novac2c.cdn.weixin.qq.com/c2c"

// InboundMedia 描述一条入站媒体（图片/语音/文件）的可下载引用。
type InboundMedia struct {
	FullURL   string
	MediaRef  string
	AESKey    string // base64(16 字节密钥)，media.aes_key
	AESKeyHex string // 图片 image_item.aeskey（32 位十六进制），优先
}

// ParseInboundMedia 从事件 payload 提取媒体引用。
func ParseInboundMedia(payload map[string]any) InboundMedia {
	str := func(key string) string {
		if v, ok := payload[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	return InboundMedia{
		FullURL:   str("full_url"),
		MediaRef:  str("media_ref"),
		AESKey:    str("aes_key"),
		AESKeyHex: str("aeskey"),
	}
}

// DownloadInboundMedia 下载并解密入站媒体。
func DownloadInboundMedia(ctx context.Context, media InboundMedia) ([]byte, error) {
	downloadURL := media.FullURL
	if downloadURL == "" {
		if media.MediaRef == "" {
			return nil, fmt.Errorf("media: missing download reference")
		}
		downloadURL = cdnBase + "/download?encrypted_query_param=" + url.QueryEscape(media.MediaRef)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("media: download HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("media: empty body")
	}

	key, err := mediaKey(media)
	if err != nil {
		return nil, err
	}
	if len(key) == 0 {
		return body, nil // 服务端未给密钥，按明文返回。
	}
	return decryptECB(key, body)
}

func mediaKey(media InboundMedia) ([]byte, error) {
	if media.AESKeyHex != "" {
		key, err := hex.DecodeString(media.AESKeyHex)
		if err != nil {
			return nil, fmt.Errorf("media: invalid hex key")
		}
		return key, nil
	}
	if media.AESKey == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(media.AESKey)
	if err != nil {
		return nil, fmt.Errorf("media: invalid base64 key")
	}
	return key, nil
}

// decryptECB 执行 AES-128-ECB 解密并去除 PKCS#7 填充。
func decryptECB(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%block.BlockSize() != 0 {
		return nil, fmt.Errorf("media: invalid ciphertext length")
	}
	out := make([]byte, len(ciphertext))
	size := block.BlockSize()
	for start := 0; start < len(ciphertext); start += size {
		block.Decrypt(out[start:start+size], ciphertext[start:start+size])
	}
	// PKCS#7 unpad
	pad := int(out[len(out)-1])
	if pad == 0 || pad > size || pad > len(out) {
		return out, nil
	}
	return out[:len(out)-pad], nil
}
