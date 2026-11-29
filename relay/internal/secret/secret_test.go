package secret

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestKey 生成一个随机的 32 字节密钥及其 base64(std) 编码。
func newTestKey(t *testing.T) ([]byte, string) {
	t.Helper()
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("生成测试密钥失败: %v", err)
	}
	return key, base64.StdEncoding.EncodeToString(key)
}

func newTestCipher(t *testing.T) *Cipher {
	t.Helper()
	_, encoded := newTestKey(t)
	c, err := New(encoded)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return c
}

func TestSealOpenRoundTrip(t *testing.T) {
	c := newTestCipher(t)

	cases := []struct {
		name      string
		plaintext []byte
	}{
		{name: "普通文本", plaintext: []byte(`{"username":"bot","password":"app pass word"}`)},
		{name: "nil", plaintext: nil},
		{name: "空切片", plaintext: []byte{}},
		{name: "含换行与空字节", plaintext: []byte("line1\nline2\x00tail")},
		{name: "中文 UTF-8", plaintext: []byte("站点凭据：测试")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, err := c.Seal(tc.plaintext)
			if err != nil {
				t.Fatalf("Seal() error = %v", err)
			}
			if !strings.HasPrefix(token, tokenPrefix) {
				t.Fatalf("Seal() token 缺少前缀 %q: %q", tokenPrefix, token)
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
			if err != nil {
				t.Fatalf("Seal() 输出不是合法 base64: %v", err)
			}
			if len(raw) < nonceSize {
				t.Fatalf("Seal() 输出长度 %d 小于 nonce 长度 %d", len(raw), nonceSize)
			}
			got, err := c.Open(token)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			if !bytes.Equal(got, tc.plaintext) {
				t.Fatalf("Open() = %q, want %q", got, tc.plaintext)
			}
		})
	}
}

func TestSealRandomNonce(t *testing.T) {
	c := newTestCipher(t)
	plaintext := []byte("same plaintext")

	first, err := c.Seal(plaintext)
	if err != nil {
		t.Fatalf("第一次 Seal() error = %v", err)
	}
	second, err := c.Seal(plaintext)
	if err != nil {
		t.Fatalf("第二次 Seal() error = %v", err)
	}
	if first == second {
		t.Fatal("两次 Seal() 结果相同，nonce 未随机化")
	}

	decodeNonce := func(token string) []byte {
		t.Helper()
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
		if err != nil {
			t.Fatalf("解码 token 失败: %v", err)
		}
		return raw[:nonceSize]
	}
	if bytes.Equal(decodeNonce(first), decodeNonce(second)) {
		t.Fatal("两次 Seal() 的 nonce 相同")
	}

	// 两条密文都必须能解密回同一明文。
	for i, token := range []string{first, second} {
		got, err := c.Open(token)
		if err != nil {
			t.Fatalf("Open(第 %d 条) error = %v", i, err)
		}
		if !bytes.Equal(got, plaintext) {
			t.Fatalf("Open(第 %d 条) = %q, want %q", i, got, plaintext)
		}
	}
}

func TestOpenWithDifferentKeyFails(t *testing.T) {
	sealer := newTestCipher(t)
	opener := newTestCipher(t)

	token, err := sealer.Seal([]byte("top secret"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	got, err := opener.Open(token)
	if err == nil {
		t.Fatalf("换钥后 Open() 成功，明文 %q，want error", got)
	}
	if !errors.Is(err, errOpenFailed) {
		t.Fatalf("换钥后 Open() error = %v, want errOpenFailed", err)
	}
	// 错误信息不得包含明文。
	if strings.Contains(err.Error(), "top secret") {
		t.Fatalf("错误信息泄漏明文: %v", err)
	}
}

func TestOpenTamperedCiphertextFails(t *testing.T) {
	c := newTestCipher(t)
	token, err := c.Seal([]byte("tamper me"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
	if err != nil {
		t.Fatalf("解码 token 失败: %v", err)
	}

	cases := []struct {
		name  string
		token string
	}{
		{
			name:  "篡改密文字节",
			token: tamperBase64(t, token, len(raw)-1, raw[len(raw)-1]^0xff),
		},
		{
			name:  "篡改 nonce 字节",
			token: tamperBase64(t, token, 0, raw[0]^0x01),
		},
		{
			name:  "截断密文",
			token: tokenPrefix + base64.StdEncoding.EncodeToString(raw[:len(raw)-1]),
		},
		{
			name:  "只有 nonce 没有密文",
			token: tokenPrefix + base64.StdEncoding.EncodeToString(raw[:nonceSize]),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.Open(tc.token)
			if err == nil {
				t.Fatalf("Open() 成功，明文 %q，want error", got)
			}
			if strings.Contains(err.Error(), "tamper me") {
				t.Fatalf("错误信息泄漏明文: %v", err)
			}
		})
	}
}

// tamperBase64 在 token 的原始字节副本上修改指定位置，再重新编码。
func tamperBase64(t *testing.T, token string, index int, value byte) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
	if err != nil {
		t.Fatalf("解码 token 失败: %v", err)
	}
	raw[index] = value
	return tokenPrefix + base64.StdEncoding.EncodeToString(raw)
}

func TestOpenInvalidFormat(t *testing.T) {
	c := newTestCipher(t)

	cases := []struct {
		name  string
		token string
	}{
		{name: "空字符串", token: ""},
		{name: "缺少版本前缀", token: base64.StdEncoding.EncodeToString(make([]byte, 40))},
		{name: "错误版本前缀", token: "v2:" + base64.StdEncoding.EncodeToString(make([]byte, 40))},
		{name: "bad base64", token: tokenPrefix + "!!!not-base64!!!"},
		{name: "前缀后为空", token: tokenPrefix},
		{name: "长度不足", token: tokenPrefix + base64.StdEncoding.EncodeToString([]byte("short"))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.Open(tc.token)
			if err == nil {
				t.Fatalf("Open(%q) 成功，明文 %q，want error", tc.token, got)
			}
			if !errors.Is(err, errInvalidToken) {
				t.Fatalf("Open(%q) error = %v, want errInvalidToken", tc.token, err)
			}
		})
	}
}

func TestNewKeyLengthErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "空字符串", input: ""},
		{name: "不是 base64", input: "definitely not base64!!!"},
		{name: "16 字节", input: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 16))},
		{name: "31 字节", input: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 31))},
		{name: "33 字节", input: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 33))},
		{name: "首尾带空白的合法密钥", input: " " + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 32)) + " "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.input)
			if err == nil {
				t.Fatalf("New() = %v, want error", c)
			}
			// 错误信息不得回显入参。
			if tc.input != "" && strings.Contains(err.Error(), tc.input) {
				t.Fatalf("New() 错误信息回显了密钥: %v", err)
			}
		})
	}
}

func TestNewFromKeyLengthErrors(t *testing.T) {
	for _, size := range []int{0, 1, 16, 31, 33, 64} {
		key := bytes.Repeat([]byte{0x02}, size)
		c, err := NewFromKey(key)
		if err == nil {
			t.Fatalf("NewFromKey(len=%d) = %v, want error", size, c)
		}
		if encoded := base64.StdEncoding.EncodeToString(key); encoded != "" && strings.Contains(err.Error(), encoded) {
			t.Fatalf("NewFromKey(len=%d) 错误信息泄漏密钥: %v", size, err)
		}
	}
}

func TestNewFromKeyCopiesKey(t *testing.T) {
	key, _ := newTestKey(t)
	c, err := NewFromKey(key)
	if err != nil {
		t.Fatalf("NewFromKey() error = %v", err)
	}
	token, err := c.Seal([]byte("payload"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}

	// 修改调用方的切片，不应影响已经构造好的 Cipher。
	clear(key)

	got, err := c.Open(token)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if string(got) != "payload" {
		t.Fatalf("Open() = %q, want %q", got, "payload")
	}
}

func TestLoadKeyMutualExclusion(t *testing.T) {
	_, encoded := newTestKey(t)

	if _, err := LoadKey("", ""); err == nil {
		t.Fatal("LoadKey(空, 空) = nil, want error")
	}
	if _, err := LoadKey(encoded, "/tmp/some-key-file"); err == nil {
		t.Fatal("LoadKey(同时设置) = nil, want error")
	}
}

func TestLoadKeyInline(t *testing.T) {
	key, encoded := newTestKey(t)

	got, err := LoadKey(encoded, "")
	if err != nil {
		t.Fatalf("LoadKey() error = %v", err)
	}
	if !bytes.Equal(got, key) {
		t.Fatal("LoadKey() 返回的密钥与输入不一致")
	}

	if _, err := LoadKey(base64.StdEncoding.EncodeToString([]byte("too short")), ""); err == nil {
		t.Fatal("LoadKey(长度不足) = nil, want error")
	}
}

func TestLoadKeyFile(t *testing.T) {
	key, encoded := newTestKey(t)

	writeKeyFile := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "encryption.key")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("写测试密钥文件失败: %v", err)
		}
		return path
	}

	t.Run("文件内容带首尾空白", func(t *testing.T) {
		path := writeKeyFile(t, "\n  "+encoded+"\n\n")
		got, err := LoadKey("", path)
		if err != nil {
			t.Fatalf("LoadKey() error = %v", err)
		}
		if !bytes.Equal(got, key) {
			t.Fatal("LoadKey() 返回的密钥与文件内容不一致")
		}
	})

	t.Run("文件不存在", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.key")
		_, err := LoadKey("", path)
		if err == nil {
			t.Fatal("LoadKey(不存在的文件) = nil, want error")
		}
		if !strings.Contains(err.Error(), path) {
			t.Fatalf("错误信息应包含路径 %q，实际 %v", path, err)
		}
	})

	t.Run("文件内容不是 base64", func(t *testing.T) {
		path := writeKeyFile(t, "<<<not base64>>>")
		_, err := LoadKey("", path)
		if err == nil {
			t.Fatal("LoadKey(非 base64) = nil, want error")
		}
		if strings.Contains(err.Error(), "<<<not base64>>>") {
			t.Fatalf("错误信息泄漏了文件内容: %v", err)
		}
	})

	t.Run("文件内容是错误长度的密钥", func(t *testing.T) {
		path := writeKeyFile(t, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 20)))
		_, err := LoadKey("", path)
		if err == nil {
			t.Fatal("LoadKey(20 字节) = nil, want error")
		}
	})

	t.Run("文件为空", func(t *testing.T) {
		path := writeKeyFile(t, "   \n\t ")
		_, err := LoadKey("", path)
		if err == nil {
			t.Fatal("LoadKey(空文件) = nil, want error")
		}
	})

	t.Run("文件不可读", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("以 root 运行时权限位无法阻止读取")
		}
		path := writeKeyFile(t, encoded)
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatalf("修改文件权限失败: %v", err)
		}
		if _, err := LoadKey("", path); err == nil {
			t.Fatal("LoadKey(不可读文件) = nil, want error")
		}
	})
}

func TestCipherNilReceiver(t *testing.T) {
	var c *Cipher
	if _, err := c.Seal([]byte("x")); err == nil {
		t.Fatal("nil Cipher.Seal() = nil, want error")
	}
	if _, err := c.Open(tokenPrefix + "AAAA"); err == nil {
		t.Fatal("nil Cipher.Open() = nil, want error")
	}
	if _, err := (&Cipher{}).Seal([]byte("x")); err == nil {
		t.Fatal("零值 Cipher.Seal() = nil, want error")
	}
}
