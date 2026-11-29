// Package secret 提供基于 AES-256-GCM 的凭据封装与密钥加载。
//
// 设计约束（见 docs/security.md「凭据」）：
//   - 密钥只来自环境变量或 Secret 文件，长度固定 32 字节（AES-256）；
//   - 密文带版本前缀，便于后续轮换算法而不破坏已存数据；
//   - 错误信息绝不包含明文、密钥或密文内容，避免凭据经日志泄漏。
//
// 本包只依赖标准库，不接收或返回任何项目内的其它类型。
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// keySize 是 AES-256 密钥长度（字节）。
	keySize = 32
	// nonceSize 是 GCM 标准 nonce 长度（字节）。
	nonceSize = 12
	// tokenPrefix 是当前密文格式的版本前缀。
	tokenPrefix = "v1:"
)

var (
	// errInvalidToken 表示密文格式非法（前缀、base64 或长度不对）。
	errInvalidToken = errors.New("secret: 密文格式非法")
	// errOpenFailed 表示认证失败：密钥不匹配或密文被篡改。
	errOpenFailed = errors.New("secret: 解密失败（密钥不匹配或密文被篡改）")
	// errCipherUninitialized 表示在零值或 nil 的 Cipher 上调用了方法。
	errCipherUninitialized = errors.New("secret: Cipher 未初始化")
)

// Cipher 封装 AES-256-GCM 的加解密能力。
//
// cipher.AEAD 本身可并发使用，Cipher 构建完成后是只读的，因此可被多个
// goroutine 共享。
type Cipher struct {
	aead cipher.AEAD
}

// New 用 base64(std) 编码的 32 字节密钥构造 Cipher。
//
// 与 LoadKey 的文件内容不同，这里的入参不做首尾空白裁剪：环境变量里出现
// 空白视为配置错误，直接报错而不是猜测调用方意图。
func New(keyBase64 string) (*Cipher, error) {
	key, err := decodeKeyBase64(keyBase64)
	if err != nil {
		return nil, err
	}
	c, err := NewFromKey(key)
	// 解码缓冲区用完即擦除，减少密钥在内存中的驻留时间。
	clear(key)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// NewFromKey 用原始 32 字节密钥构造 Cipher；长度不是 32 字节时返回 error。
func NewFromKey(key []byte) (*Cipher, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("secret: 密钥长度必须为 %d 字节，实际为 %d 字节", keySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		// 长度已在上面校验，这里只是防御性分支；不把底层错误直接透出，
		// 避免未来实现变化时把密钥相关细节带进日志。
		return nil, errors.New("secret: 初始化 AES 失败")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("secret: 初始化 GCM 失败")
	}
	return &Cipher{aead: aead}, nil
}

// LoadKey 从两个互斥来源之一读取 32 字节密钥：
//   - inlineBase64：base64(std) 编码的密钥，通常直接来自环境变量；
//   - filePath：文件路径，文件内容允许首尾空白，内部必须是 base64(std)
//     编码的 32 字节密钥。
//
// inlineBase64 与 filePath 必须恰好设置一个：同时设置或都未设置都返回 error。
// 文件不存在或不可读返回 error；错误信息只包含路径与失败原因，不包含文件
// 内容或密钥。
func LoadKey(inlineBase64, filePath string) ([]byte, error) {
	hasInline := inlineBase64 != ""
	hasFile := filePath != ""

	switch {
	case hasInline && hasFile:
		return nil, errors.New("secret: inlineBase64 与 filePath 必须恰好设置一个，当前两者都设置了")
	case !hasInline && !hasFile:
		return nil, errors.New("secret: 必须设置 inlineBase64 或 filePath 之一")
	}

	if hasInline {
		return decodeKeyBase64(inlineBase64)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		// *PathError 只带路径与 errno，不含文件内容。
		return nil, fmt.Errorf("secret: 读取密钥文件失败: %w", err)
	}
	// 文件允许首尾空白（编辑器换行、Secret 挂载的结尾换行等）。
	key, err := decodeKeyBase64(strings.TrimSpace(string(data)))
	clear(data)
	if err != nil {
		return nil, fmt.Errorf("secret: 密钥文件 %s 内容非法: %w", filePath, err)
	}
	return key, nil
}

// Seal 加密 plaintext，返回 "v1:" + base64(std, nonce || ciphertext)。
//
// 每次调用都用 crypto/rand 生成新的 12 字节 nonce，因此同一明文两次加密的
// 结果不同。Seal(nil) 与 Seal([]byte{}) 都是合法输入。
func (c *Cipher) Seal(plaintext []byte) (string, error) {
	if c == nil || c.aead == nil {
		return "", errCipherUninitialized
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secret: 生成 nonce 失败: %w", err)
	}
	sealed := c.aead.Seal(nil, nonce, plaintext, nil)
	token := make([]byte, 0, nonceSize+len(sealed))
	token = append(token, nonce...)
	token = append(token, sealed...)
	return tokenPrefix + base64.StdEncoding.EncodeToString(token), nil
}

// Open 解密 Seal 产生的 token，校验版本前缀、base64 编码与 nonce 长度。
//
// 篡改、换钥、非法格式都返回 error；错误信息不包含明文或密钥。
func (c *Cipher) Open(token string) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, errCipherUninitialized
	}
	body, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok {
		return nil, fmt.Errorf("%w: 缺少 %q 版本前缀", errInvalidToken, tokenPrefix)
	}
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil, fmt.Errorf("%w: base64 解码失败", errInvalidToken)
	}
	if len(raw) < nonceSize+c.aead.Overhead() {
		return nil, fmt.Errorf("%w: 长度不足（至少需要 %d 字节）", errInvalidToken, nonceSize+c.aead.Overhead())
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, errOpenFailed
	}
	return plaintext, nil
}

// decodeKeyBase64 解码 base64(std) 编码的密钥，并校验长度为 32 字节。
func decodeKeyBase64(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("secret: 密钥不是合法的 base64(std) 编码")
	}
	if len(key) != keySize {
		clear(key)
		return nil, fmt.Errorf("secret: 密钥必须为 %d 字节，解码后为 %d 字节", keySize, len(key))
	}
	return key, nil
}
