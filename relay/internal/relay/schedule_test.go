package relay

import (
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"time"
)

func TestParseScheduledPublishCommand(t *testing.T) {
	cmd := parseCommand("定时发布 12 2026-12-03 18:00")
	if cmd.kind != cmdSchedulePublish || cmd.postID != 12 || cmd.scheduleRaw != "2026-12-03 18:00" {
		t.Fatalf("cmd = %+v", cmd)
	}
	if got := parseCommand("schedule #7 2026-12-03 18:00"); got.kind != cmdSchedulePublish || got.postID != 7 {
		t.Fatalf("schedule en = %+v", got)
	}
	if got := parseCommand("定时发布 12"); got.kind != cmdUnknown {
		t.Fatalf("missing time must be unknown, got %+v", got)
	}
}

func TestScheduleToGMT(t *testing.T) {
	now := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	local, gmt, err := scheduleToGMT("2026-12-03 18:00", "Asia/Shanghai", now)
	if err != nil {
		t.Fatalf("scheduleToGMT() error = %v", err)
	}
	if local != "2026-12-03 18:00" || gmt != "2026-12-03T10:00:00Z" {
		t.Fatalf("local=%q gmt=%q", local, gmt)
	}
	// 当日 HH:MM
	_, gmt2, err := scheduleToGMT("19:30", "Asia/Shanghai", now)
	if err != nil || gmt2 != "2026-12-02T11:30:00Z" {
		t.Fatalf("HH:MM gmt=%q err=%v", gmt2, err)
	}
	// 太早或非法
	if _, _, err := scheduleToGMT("2026-12-02 06:00", "Asia/Shanghai", now); err == nil {
		t.Fatal("too-soon schedule must fail")
	}
	if _, _, err := scheduleToGMT("not a time", "Asia/Shanghai", now); err == nil {
		t.Fatal("bad schedule must fail")
	}
	// 非法时区回落到 UTC
	_, gmt3, err := scheduleToGMT("2026-12-03 18:00", "Invalid/Zone", now)
	if err != nil || gmt3 != "2026-12-03T18:00:00Z" {
		t.Fatalf("fallback gmt=%q err=%v", gmt3, err)
	}
}

func TestParseSiteEventsCommand(t *testing.T) {
	for _, text := range []string{"站点事件", "最新事件", "事件", "events"} {
		if got := parseCommand(text); got.kind != cmdSiteEvents {
			t.Fatalf("parseCommand(%q) = %+v, want cmdSiteEvents", text, got)
		}
	}
}

func TestRenderSiteEvents(t *testing.T) {
	empty := renderSiteEvents("示例站点", nil)
	if empty == "" {
		t.Fatal("empty render must not be empty")
	}
	events := []store.SiteEvent{
		{EventType: "comment.pending", Summary: "评论 #3 待审核", OccurredAt: "2026-12-02T10:00:00Z"},
		{EventType: "post.updated", Summary: "文章 12 被更新", OccurredAt: "2026-12-02T09:00:00Z"},
	}
	out := renderSiteEvents("示例站点", events)
	for _, want := range []string{"待审评论：", "文章更新：", "评论 #3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q: %s", want, out)
		}
	}
}
