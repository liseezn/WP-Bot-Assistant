package channel

import (
	"crypto/aes"
	"testing"
)

func padPKCS7(data []byte, blockSize int) []byte {
	pad := blockSize - len(data)%blockSize
	for i := 0; i < pad; i++ {
		data = append(data, byte(pad))
	}
	return data
}

func TestDecryptECBRoundtrip(t *testing.T) {
	key := []byte("0123456789abcdef")
	plaintext := []byte("hello wechat media")
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	padded := padPKCS7(append([]byte(nil), plaintext...), block.BlockSize())
	ciphertext := make([]byte, len(padded))
	for i := 0; i < len(padded); i += block.BlockSize() {
		block.Encrypt(ciphertext[i:i+block.BlockSize()], padded[i:i+block.BlockSize()])
	}
	got, err := decryptECB(key, ciphertext)
	if err != nil {
		t.Fatalf("decryptECB: %v", err)
	}
	if string(got) != string(plaintext) {
		t.Fatalf("got %q, want %q", got, plaintext)
	}
}
