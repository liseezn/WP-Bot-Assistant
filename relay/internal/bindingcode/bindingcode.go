// Package bindingcode 负责一次性绑定码的生成、规范化与哈希。
//
// 约定（docs/error-codes.md 第 4 节、docs/database-schema.md）：
//   - 码是 8 位大写字母+数字，排除容易混淆的 I、O、0、1；
//   - 展示时按 4-4 分组（XXXX-XXXX），输入时忽略大小写、空格与连字符；
//   - 数据库只存 SHA-256 十六进制哈希，明文只出现一次（管理员生成时）。
package bindingcode

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Length 是绑定码的字符数（不含展示用分组符）。
const Length = 8

// alphabet 是绑定码字符表：去掉 I、O、0、1，降低人工抄写错误。
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// Generate 用 crypto/rand 生成一个新绑定码（未分组的大写形式）。
func Generate() (string, error) {
	const maxByte = 256 - (256 % len(alphabet))
	out := make([]byte, 0, Length)
	buffer := make([]byte, Length)
	for len(out) < Length {
		if _, err := rand.Read(buffer); err != nil {
			return "", err
		}
		for _, value := range buffer {
			if int(value) >= maxByte {
				continue
			}
			out = append(out, alphabet[int(value)%len(alphabet)])
			if len(out) == Length {
				break
			}
		}
	}
	return string(out), nil
}

// Format 返回给人阅读的分组形式，例如 "ABCD-EFGH"。
func Format(code string) string {
	normalized, ok := Normalize(code)
	if !ok {
		return code
	}
	return normalized[:4] + "-" + normalized[4:]
}

// Normalize 规范化用户输入：去空格与连字符、转大写，并校验字符集与长度。
//
// 返回 false 表示形状不合法；调用方按 AUTH_BINDING_CODE_INVALID 处理，
// 不区分「格式错」与「不存在」，避免泄露有效码空间信息。
func Normalize(raw string) (string, bool) {
	cleaned := strings.ToUpper(strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '-':
			return -1
		default:
			return r
		}
	}, raw))
	if len(cleaned) != Length {
		return "", false
	}
	for _, r := range cleaned {
		if !strings.ContainsRune(alphabet, r) {
			return "", false
		}
	}
	return cleaned, true
}

// Hash 返回规范化绑定码的 SHA-256 十六进制摘要；形状不合法时返回空字符串。
func Hash(raw string) string {
	normalized, ok := Normalize(raw)
	if !ok {
		return ""
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// ErrMalformed 是形状不合法的哨兵错误，便于调用方区分。
var ErrMalformed = errors.New("bindingcode: malformed code")
