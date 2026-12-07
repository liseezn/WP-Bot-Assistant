package relay

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestAuditEventsDocumented 保证代码里发出的事件都在 docs/observability.md 登记。
//
// 只扫描 audit 调用所在行的字符串字面量，容忍带点的域名事件（如 tool.executed）。
func TestAuditEventsDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "observability.md"))
	if err != nil {
		t.Fatalf("read observability doc: %v", err)
	}
	documented := string(doc)

	eventRE := regexp.MustCompile(`"([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+)"`)
	missing := map[string]bool{}
	for _, dir := range []string{".", filepath.Join("..", "admin"), filepath.Join("..", "setup")} {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read dir %s: %v", dir, err)
		}
		for _, entry := range files {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			for _, line := range strings.Split(string(body), "\n") {
				if !strings.Contains(line, "audit") {
					continue
				}
				for _, match := range eventRE.FindAllStringSubmatch(line, -1) {
					event := match[1]
					if !strings.Contains(documented, event) {
						missing[event] = true
					}
				}
			}
		}
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for event := range missing {
			names = append(names, event)
		}
		t.Fatalf("audit events missing from docs/observability.md: %s", strings.Join(names, ", "))
	}
}
