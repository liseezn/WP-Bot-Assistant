package main

import (
	"bytes"
	"testing"
)

func TestRunChannelUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if code := runChannel(nil, &stdout, &stderr); code != exitUsage {
		t.Fatalf("no args code = %d, want %d", code, exitUsage)
	}
	if code := runChannel([]string{"unknown"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("unknown subcommand code = %d, want %d", code, exitUsage)
	}
	if code := runChannel([]string{"stdio", "extra"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("stdio extra arg code = %d, want %d", code, exitUsage)
	}
}

func TestRunChannelLoginRequiresCredentialRef(t *testing.T) {
	var stdout, stderr bytes.Buffer
	t.Setenv("ILINK_CREDENTIAL_REF", "")
	if code := runChannel([]string{"login"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("login without credential ref code = %d, want %d", code, exitUsage)
	}
	if code := runChannel([]string{"login", "--credential-ref", "/tmp/x.json", "--timeout", "-1s"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("negative timeout code = %d, want %d", code, exitUsage)
	}
}
