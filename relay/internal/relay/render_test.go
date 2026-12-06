package relay

import (
	"strings"
	"testing"
)

func TestSplitSegmentsKeepsURLIntact(t *testing.T) {
	url := "https://blog.example.com/wp-content/uploads/2026/12/very-long-photo-name-here.png"
	text := strings.Repeat("字", 470) + "\n" + url + "\n" + strings.Repeat("尾", 200)
	segments := splitSegments(text)
	found := false
	for _, segment := range segments {
		if strings.Contains(segment, "https://") {
			if !strings.Contains(segment, url) {
				t.Fatalf("URL truncated in segment: %q", segment)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("URL not found in any segment: %+v", segments)
	}
}
