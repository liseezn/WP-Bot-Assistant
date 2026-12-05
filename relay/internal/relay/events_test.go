package relay

import (
	"context"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func fixedClock() time.Time {
	return time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)
}

func newPollerForFixture(t *testing.T, f *fixture) *EventPoller {
	t.Helper()
	poller := NewEventPoller(f.store, f.cipher, f.processor.cfg, discardLogger(),
		func(string, string, string, string) (WPClient, error) { return f.fake, nil })
	poller.now = fixedClock
	return poller
}

func TestEventPollerStoresAndAdvancesCursor(t *testing.T) {
	f := newFixture(t)
	since := fixedClock().Add(-24 * time.Hour).Format("2006-01-02T15:04:05Z")
	f.fake.events = wpclient.EventList{
		Items: []wpclient.Event{
			{
				EventID: "evt_01", Type: "comment.pending",
				Object:     wpclient.EventObject{Type: "comment", ID: 456, PostID: 11},
				Summary:    "新评论待审核：访客A",
				OccurredAt: "2026-11-29T03:00:00Z",
			},
			{
				EventID: "evt_02", Type: "post.updated",
				Object:     wpclient.EventObject{Type: "post", ID: 11},
				Summary:    "季度更新",
				OccurredAt: "2026-11-29T04:00:00Z",
			},
		},
		NextSince: "2026-11-29T04:00:00Z",
	}

	poller := newPollerForFixture(t, f)
	stored, err := poller.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce() error = %v", err)
	}
	if stored != 2 {
		t.Fatalf("stored = %d, want 2", stored)
	}
	if f.fake.lastEventsParams.Since != since {
		t.Fatalf("first since = %q, want lookback start %q", f.fake.lastEventsParams.Since, since)
	}

	events, err := f.store.ListSiteEvents(context.Background(), 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("ListSiteEvents() = (%d, %v)", len(events), err)
	}
	cursor, ok, err := f.store.GetSiteEventCursor(context.Background(), f.site.ID)
	if err != nil || !ok || cursor != "2026-11-29T04:00:00Z" {
		t.Fatalf("cursor = (%q, %t, %v)", cursor, ok, err)
	}

	// 第二轮：插件重复投递同一批事件，只推进游标、不重复落库。
	f.fake.events.NextSince = "2026-11-29T05:00:00Z"
	stored, err = poller.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("second PollOnce() error = %v", err)
	}
	if stored != 0 {
		t.Fatalf("stored = %d, want 0 (deduplicated)", stored)
	}
	if f.fake.lastEventsParams.Since != "2026-11-29T04:00:00Z" {
		t.Fatalf("second since = %q, want previous next_since", f.fake.lastEventsParams.Since)
	}
	cursor, _, _ = f.store.GetSiteEventCursor(context.Background(), f.site.ID)
	if cursor != "2026-11-29T05:00:00Z" {
		t.Fatalf("cursor = %q, want advanced", cursor)
	}
	if count, _ := f.store.ListSiteEvents(context.Background(), 10); len(count) != 2 {
		t.Fatalf("events after duplicate poll = %d, want 2", len(count))
	}
}

func TestEventPollerKeepsCursorOnFailure(t *testing.T) {
	f := newFixture(t)
	f.fake.eventsErr = &wpclient.Error{Code: "SITE_UNREACHABLE", Retryable: true}

	poller := newPollerForFixture(t, f)
	stored, err := poller.PollOnce(context.Background())
	if err == nil {
		t.Fatal("PollOnce() error = nil, want error")
	}
	if stored != 0 {
		t.Fatalf("stored = %d, want 0", stored)
	}
	if _, ok, _ := f.store.GetSiteEventCursor(context.Background(), f.site.ID); ok {
		t.Fatal("cursor must not advance on failure")
	}
}

func TestEventPollerMissingNextSince(t *testing.T) {
	f := newFixture(t)
	f.fake.events = wpclient.EventList{
		Items: []wpclient.Event{{
			EventID: "evt_01", Type: "comment.pending",
			Object:     wpclient.EventObject{Type: "comment", ID: 456},
			OccurredAt: "2026-11-29T03:00:00Z",
		}},
		NextSince: "",
	}
	poller := newPollerForFixture(t, f)
	if _, err := poller.PollOnce(context.Background()); err == nil {
		t.Fatal("PollOnce() error = nil, want missing next_since error")
	}
	if _, ok, _ := f.store.GetSiteEventCursor(context.Background(), f.site.ID); ok {
		t.Fatal("cursor must not advance when next_since is missing")
	}
	// 已落库的事件保留，重复拉取时靠主键去重。
	if events, _ := f.store.ListSiteEvents(context.Background(), 10); len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
}

func TestEventPollerNoSites(t *testing.T) {
	f := newFixture(t)
	if _, err := f.store.DB().Exec(`UPDATE sites SET status = 'disabled'`); err != nil {
		t.Fatalf("disable site: %v", err)
	}
	poller := newPollerForFixture(t, f)
	stored, err := poller.PollOnce(context.Background())
	if err != nil || stored != 0 {
		t.Fatalf("PollOnce() = (%d, %v), want (0, nil)", stored, err)
	}
}

func TestEventPollerBackoff(t *testing.T) {
	poller := &EventPoller{interval: time.Minute}
	if got := poller.nextInterval(); got != time.Minute {
		t.Fatalf("healthy interval = %v", got)
	}
	poller.failures = 1
	if got := poller.nextInterval(); got != 2*time.Minute {
		t.Fatalf("first failure interval = %v", got)
	}
	poller.failures = 10
	if got := poller.nextInterval(); got != 30*time.Minute {
		t.Fatalf("capped interval = %v", got)
	}
}
