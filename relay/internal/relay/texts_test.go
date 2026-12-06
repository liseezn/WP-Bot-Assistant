package relay

import (
	"strings"
	"testing"
)

func TestFriendlyErrorRestNoRoute(t *testing.T) {
	text := friendlyError("rest_no_route")
	if !strings.Contains(text, "路径前缀") {
		t.Fatalf("friendlyError(rest_no_route) = %q", text)
	}
}
