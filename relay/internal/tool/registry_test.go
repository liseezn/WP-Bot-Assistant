package tool

import (
	"strings"
	"testing"
)

func TestPromptForSelectsRelevantTools(t *testing.T) {
	r := Default()
	prompt := r.PromptFor("帮我发布 42 号文章")
	for _, want := range []string{"wp_publish_post", "get_help", "wp_list_sites"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %s", want)
		}
	}
	if strings.Contains(prompt, "wp_set_seo") {
		t.Fatal("unrelated tool wp_set_seo should be omitted")
	}
	full := r.PromptFor("随便聊聊")
	if !strings.Contains(full, "wp_set_seo") || !strings.Contains(full, "wp_create_draft") {
		t.Fatal("fallback must contain all tools")
	}
	if got := strings.Count(prompt, "\n- "); got > maxPromptTools {
		t.Fatalf("tools = %d, want <= %d", got, maxPromptTools)
	}
}
