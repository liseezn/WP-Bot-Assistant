package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

func TestParseTaskCommand(t *testing.T) {
	if cmd := parseCommand("任务"); cmd.kind != cmdTask {
		t.Fatalf("任务 = %+v", cmd)
	}
	if cmd := parseCommand("任务 3"); cmd.kind != cmdTask || cmd.postID != 3 {
		t.Fatalf("任务 3 = %+v", cmd)
	}
}

func TestHandleTaskListEmpty(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), f.inbound("t1", "任务"))
	if reply.ErrorCode != "" || !strings.Contains(replyPlainText(reply), "没有任务") {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestRenderTask(t *testing.T) {
	task := store.Task{ID: 7, Action: "post.publish", Status: "failed", AttemptCount: 2, MaxAttempts: 5,
		LastErrorCode: strPtr("WP_UPSTREAM_ERROR"), UpdatedAt: "2026-12-05T10:00:00Z"}
	text := renderTask("blog", task)
	if !strings.Contains(text, "任务 #7") || !strings.Contains(text, "失败") || !strings.Contains(text, "WP_UPSTREAM_ERROR") {
		t.Fatalf("renderTask = %q", text)
	}
}

func TestParseAssistantDSMLToolCall(t *testing.T) {
	content := "<||DSML|| calls>\n<||DSML|| invoke name=\"wp_get_post\">\n<||DSML|| parameter name=\"arguments\" string=\"false\">{\"post_id\": 1075}</||DSML|| parameter>\n</||DSML|| invoke>\n</||DSML|| calls>"
	out, err := parseAssistantOutput(content)
	if err != nil {
		t.Fatalf("parseAssistantOutput error = %v", err)
	}
	if out.ToolCall == nil || out.ToolCall.Name != "wp_get_post" {
		t.Fatalf("tool call = %+v", out.ToolCall)
	}
	if strings.Contains(out.Reply, "DSML") {
		t.Fatalf("reply leaked markup: %q", out.Reply)
	}
}
