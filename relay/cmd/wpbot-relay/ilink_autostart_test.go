package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCredentialFileExists(t *testing.T) {
	dir := t.TempDir()
	if credentialFileExists("") || credentialFileExists(filepath.Join(dir, "missing.json")) {
		t.Fatal("missing/empty path must be false")
	}
	path := filepath.Join(dir, "token.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !credentialFileExists(path) {
		t.Fatal("existing regular file must be true")
	}
	if credentialFileExists(dir) {
		t.Fatal("directory must be false")
	}
}
