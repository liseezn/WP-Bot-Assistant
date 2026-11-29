package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// 站点事件与游标的仓储层测试：覆盖 migrations/0003_site_events.sql 的游标 upsert、
// event_id 去重、按 occurred_at 倒序读取、limit 归一化与外键级联清理。
// 复用 repo_test.go 的 openMigratedStore / requireTimestamp / countRows 与
// repo_sites_test.go 的 mustCreateSite，不重复定义同名辅助函数。

func TestSiteEventCursorRoundTrip(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	site := mustCreateSite(t, st, "https://cursor.example", "Cursor")
	otherSite := mustCreateSite(t, st, "https://cursor-other.example", "CursorOther")

	// 新站点没有游标：ok 必须为 false，不能把空字符串当「有游标」。
	nextSince, ok, err := st.GetSiteEventCursor(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteEventCursor(fresh) error = %v", err)
	}
	if ok || nextSince != "" {
		t.Fatalf("GetSiteEventCursor(fresh) = (%q, %v), want (\"\", false)", nextSince, ok)
	}

	firstSince := "2026-11-29T03:00:00.000Z"
	firstUpdatedAt := "2026-11-29T03:00:05.000Z"
	if err := st.SaveSiteEventCursor(ctx, site.ID, firstSince, firstUpdatedAt); err != nil {
		t.Fatalf("first SaveSiteEventCursor() error = %v", err)
	}
	nextSince, ok, err = st.GetSiteEventCursor(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteEventCursor() error = %v", err)
	}
	if !ok || nextSince != firstSince {
		t.Fatalf("GetSiteEventCursor() = (%q, %v), want (%q, true)", nextSince, ok, firstSince)
	}
	if got := siteEventCursorUpdatedAt(t, st, site.ID); got != firstUpdatedAt {
		t.Fatalf("site_event_cursors.updated_at = %q, want caller supplied %q", got, firstUpdatedAt)
	}

	// 幂等更新：同一站点再次保存覆盖 next_since 与 updated_at，不产生第二行。
	secondSince := "2026-11-29T03:05:00.000Z"
	secondUpdatedAt := "2026-11-29T03:05:07.000Z"
	if err := st.SaveSiteEventCursor(ctx, site.ID, secondSince, secondUpdatedAt); err != nil {
		t.Fatalf("second SaveSiteEventCursor() error = %v", err)
	}
	nextSince, ok, err = st.GetSiteEventCursor(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteEventCursor() after overwrite error = %v", err)
	}
	if !ok || nextSince != secondSince {
		t.Fatalf("GetSiteEventCursor() after overwrite = (%q, %v), want (%q, true)", nextSince, ok, secondSince)
	}
	if got := siteEventCursorUpdatedAt(t, st, site.ID); got != secondUpdatedAt {
		t.Fatalf("site_event_cursors.updated_at after overwrite = %q, want %q", got, secondUpdatedAt)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_event_cursors WHERE site_id = ?`, site.ID); got != 1 {
		t.Fatalf("site_event_cursors rows = %d, want 1 (site_id is the primary key)", got)
	}

	// 游标按 site_id 隔离：另一站点保存自己的游标，不影响已记录的站点。
	otherSince := "2026-11-29T02:00:00.000Z"
	if err := st.SaveSiteEventCursor(ctx, otherSite.ID, otherSince, "2026-11-29T02:00:01.000Z"); err != nil {
		t.Fatalf("SaveSiteEventCursor(other site) error = %v", err)
	}
	if nextSince, ok, err = st.GetSiteEventCursor(ctx, site.ID); err != nil || !ok || nextSince != secondSince {
		t.Fatalf("GetSiteEventCursor(site) after other site save = (%q, %v, %v), want (%q, true, nil)",
			nextSince, ok, err, secondSince)
	}

	// 外键：站点不存在时写入被拒绝，避免留下孤儿游标。
	if err := st.SaveSiteEventCursor(ctx, site.ID+9999, "2026-11-29T04:00:00.000Z", "2026-11-29T04:00:01.000Z"); err == nil {
		t.Fatal("SaveSiteEventCursor(unknown site) error = nil, want FOREIGN KEY error")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_event_cursors`); got != 2 {
		t.Fatalf("site_event_cursors rows after rejected write = %d, want 2", got)
	}
}

func TestInsertSiteEventDeduplicatesByEventID(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	site := mustCreateSite(t, st, "https://events.example", "Events")

	in := InsertSiteEventInput{
		EventID:    "evt_01J8Z4A7B8C9D0E1F2G3H4J5K6",
		SiteID:     site.ID,
		EventType:  "comment.pending",
		ObjectType: "comment",
		ObjectID:   "456",
		OccurredAt: "2026-11-29T03:00:00.000Z",
		Summary:    "新评论待审核：访客A",
		ReceivedAt: "2026-11-29T03:00:02.000Z",
	}

	inserted, err := st.InsertSiteEvent(ctx, in)
	if err != nil {
		t.Fatalf("first InsertSiteEvent() error = %v", err)
	}
	if !inserted {
		t.Fatal("first InsertSiteEvent() inserted = false, want true")
	}

	// 重复投递：同一 event_id 返回 false 且不报错，已落库摘要与时间不被覆盖
	// （插件摘要可能是审核后的文案，重复投递不应回退）。
	duplicate := in
	duplicate.EventType = "comment.approved"
	duplicate.Summary = "被重复投递改写的摘要"
	duplicate.OccurredAt = "2026-11-29T09:00:00.000Z"
	duplicate.ReceivedAt = "2026-11-29T09:00:01.000Z"
	inserted, err = st.InsertSiteEvent(ctx, duplicate)
	if err != nil {
		t.Fatalf("duplicate InsertSiteEvent() error = %v, want nil", err)
	}
	if inserted {
		t.Fatal("duplicate InsertSiteEvent() inserted = true, want false")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events`); got != 1 {
		t.Fatalf("site_events rows after duplicate delivery = %d, want 1", got)
	}

	events, err := st.ListSiteEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListSiteEvents() error = %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("ListSiteEvents() len = %d, want 1", len(events))
	}
	got := events[0]
	if got.EventID != in.EventID || got.SiteID != site.ID || got.EventType != in.EventType {
		t.Fatalf("event identity = (%q, %d, %q), want (%q, %d, %q)",
			got.EventID, got.SiteID, got.EventType, in.EventID, site.ID, in.EventType)
	}
	if got.ObjectType != "comment" || got.ObjectID != "456" {
		t.Fatalf("event object = (%q, %q), want (comment, 456)", got.ObjectType, got.ObjectID)
	}
	if got.Summary != in.Summary {
		t.Fatalf("event Summary = %q, want original %q (duplicate delivery must not overwrite)", got.Summary, in.Summary)
	}
	if got.OccurredAt != in.OccurredAt || got.ReceivedAt != in.ReceivedAt {
		t.Fatalf("event times = (%q, %q), want original (%q, %q)",
			got.OccurredAt, got.ReceivedAt, in.OccurredAt, in.ReceivedAt)
	}
	requireTimestamp(t, "occurred_at", got.OccurredAt)
	requireTimestamp(t, "received_at", got.ReceivedAt)

	// 可空对象列：没有关联对象的事件（如 post.updated 之外的站点级事件）读出空字符串。
	noObject := in
	noObject.EventID = "evt_without_object"
	noObject.EventType = "site.updated"
	noObject.ObjectType = ""
	noObject.ObjectID = ""
	if inserted, err = st.InsertSiteEvent(ctx, noObject); err != nil || !inserted {
		t.Fatalf("InsertSiteEvent(no object) = (%v, %v), want (true, nil)", inserted, err)
	}

	// ReceivedAt 为空时补当前时间，不能把空字符串写进时间列。
	fallback := in
	fallback.EventID = "evt_without_received_at"
	fallback.ReceivedAt = ""
	if inserted, err = st.InsertSiteEvent(ctx, fallback); err != nil || !inserted {
		t.Fatalf("InsertSiteEvent(empty received_at) = (%v, %v), want (true, nil)", inserted, err)
	}
	var fallbackReceivedAt string
	if err := st.DB().QueryRow(
		`SELECT received_at FROM site_events WHERE event_id = ?`, fallback.EventID,
	).Scan(&fallbackReceivedAt); err != nil {
		t.Fatalf("read received_at: %v", err)
	}
	requireTimestamp(t, "received_at", fallbackReceivedAt)

	// 外键：site_id 不存在必须报错（Store.Open 已强制 PRAGMA foreign_keys=ON），
	// 且失败的事件不落库。
	orphan := in
	orphan.EventID = "evt_orphan_site"
	orphan.SiteID = site.ID + 9999
	inserted, err = st.InsertSiteEvent(ctx, orphan)
	if err == nil {
		t.Fatalf("InsertSiteEvent(unknown site) = (%v, nil), want FOREIGN KEY error", inserted)
	}
	if inserted {
		t.Fatal("InsertSiteEvent(unknown site) inserted = true, want false")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events`); got != 3 {
		t.Fatalf("site_events rows after rejected insert = %d, want 3", got)
	}
}

func TestListSiteEventsOrdersAndNormalizesLimit(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	// 空库返回非 nil 空切片：调用方可直接 range。
	empty, err := st.ListSiteEvents(ctx, 5)
	if err != nil {
		t.Fatalf("ListSiteEvents(empty) error = %v", err)
	}
	if empty == nil {
		t.Fatal("ListSiteEvents(empty) = nil, want non-nil empty slice")
	}
	if len(empty) != 0 {
		t.Fatalf("ListSiteEvents(empty) len = %d, want 0", len(empty))
	}

	site := mustCreateSite(t, st, "https://list.example", "List")
	base := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)

	// 故意乱序插入：读取顺序只能由 occurred_at 决定，不能等于插入顺序。
	for _, offset := range []int{2, 0, 4, 1, 3} {
		mustInsertSiteEvent(t, st, site.ID, fmt.Sprintf("evt_order_%03d", offset), siteEventTimeAt(base, offset))
	}
	events, err := st.ListSiteEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListSiteEvents() error = %v", err)
	}
	if len(events) != 5 {
		t.Fatalf("ListSiteEvents() len = %d, want 5", len(events))
	}
	for i, event := range events {
		wantID := fmt.Sprintf("evt_order_%03d", 4-i)
		if event.EventID != wantID {
			t.Fatalf("ListSiteEvents()[%d] = %q, want %q (descending occurred_at)", i, event.EventID, wantID)
		}
		if event.SiteID != site.ID {
			t.Fatalf("ListSiteEvents()[%d].SiteID = %d, want %d", i, event.SiteID, site.ID)
		}
		if i > 0 && events[i-1].OccurredAt < event.OccurredAt {
			t.Fatalf("ListSiteEvents() not descending at %d: %q before %q",
				i, events[i-1].OccurredAt, event.OccurredAt)
		}
	}

	// limit<=0 归一化为默认值 20：插入到 25 条后仍只返回最近 20 条。
	for offset := 5; offset < 25; offset++ {
		mustInsertSiteEvent(t, st, site.ID, fmt.Sprintf("evt_order_%03d", offset), siteEventTimeAt(base, offset))
	}
	for _, limit := range []int{0, -3} {
		events, err = st.ListSiteEvents(ctx, limit)
		if err != nil {
			t.Fatalf("ListSiteEvents(%d) error = %v", limit, err)
		}
		if len(events) != defaultSiteEventLimit {
			t.Fatalf("ListSiteEvents(%d) len = %d, want default %d", limit, len(events), defaultSiteEventLimit)
		}
		if events[0].EventID != "evt_order_024" || events[len(events)-1].EventID != "evt_order_005" {
			t.Fatalf("ListSiteEvents(%d) = %q..%q, want evt_order_024..evt_order_005",
				limit, events[0].EventID, events[len(events)-1].EventID)
		}
	}

	// 显式 limit 精确生效。
	events, err = st.ListSiteEvents(ctx, 3)
	if err != nil {
		t.Fatalf("ListSiteEvents(3) error = %v", err)
	}
	if len(events) != 3 || events[0].EventID != "evt_order_024" || events[2].EventID != "evt_order_022" {
		t.Fatalf("ListSiteEvents(3) = %v, want 3 newest events first", eventIDs(events))
	}

	// limit 超过上限归一化为 200：插入到 225 条后最多返回 200 条。
	for offset := 25; offset < 225; offset++ {
		mustInsertSiteEvent(t, st, site.ID, fmt.Sprintf("evt_order_%03d", offset), siteEventTimeAt(base, offset))
	}
	events, err = st.ListSiteEvents(ctx, 1000)
	if err != nil {
		t.Fatalf("ListSiteEvents(1000) error = %v", err)
	}
	if len(events) != maxSiteEventLimit {
		t.Fatalf("ListSiteEvents(1000) len = %d, want capped %d", len(events), maxSiteEventLimit)
	}
	if events[0].EventID != "evt_order_224" || events[len(events)-1].EventID != "evt_order_025" {
		t.Fatalf("ListSiteEvents(1000) = %q..%q, want evt_order_224..evt_order_025",
			events[0].EventID, events[len(events)-1].EventID)
	}

	// occurred_at 同秒并列（ADR-0003 明确存在）：以 event_id 升序固定次序，查询结果稳定。
	tieAt := siteEventTimeAt(base, 1000)
	mustInsertSiteEvent(t, st, site.ID, "evt_tie_b", tieAt)
	mustInsertSiteEvent(t, st, site.ID, "evt_tie_a", tieAt)
	events, err = st.ListSiteEvents(ctx, 2)
	if err != nil {
		t.Fatalf("ListSiteEvents(tie) error = %v", err)
	}
	if len(events) != 2 || events[0].EventID != "evt_tie_a" || events[1].EventID != "evt_tie_b" {
		t.Fatalf("ListSiteEvents(tie) = %v, want [evt_tie_a evt_tie_b] for deterministic tie-break", eventIDs(events))
	}
}

func TestSiteDeleteCascadesSiteEventsAndCursor(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	siteA := mustCreateSite(t, st, "https://cascade-a.example", "CascadeA")
	siteB := mustCreateSite(t, st, "https://cascade-b.example", "CascadeB")

	cursorAt := "2026-11-29T03:00:00.000Z"
	for _, site := range []Site{siteA, siteB} {
		mustInsertSiteEvent(t, st, site.ID, fmt.Sprintf("evt_site_%d", site.ID), cursorAt)
		if err := st.SaveSiteEventCursor(ctx, site.ID, cursorAt, cursorAt); err != nil {
			t.Fatalf("SaveSiteEventCursor(site=%d) error = %v", site.ID, err)
		}
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events`); got != 2 {
		t.Fatalf("site_events rows before delete = %d, want 2", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_event_cursors`); got != 2 {
		t.Fatalf("site_event_cursors rows before delete = %d, want 2", got)
	}

	// ADR-0003 约束：站点删除时清理其游标与事件记录（ON DELETE CASCADE）。
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, siteA.ID); err != nil {
		t.Fatalf("delete site A: %v", err)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events WHERE site_id = ?`, siteA.ID); got != 0 {
		t.Fatalf("site_events rows for deleted site = %d, want 0", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_event_cursors WHERE site_id = ?`, siteA.ID); got != 0 {
		t.Fatalf("site_event_cursors rows for deleted site = %d, want 0", got)
	}
	if _, ok, err := st.GetSiteEventCursor(ctx, siteA.ID); err != nil || ok {
		t.Fatalf("GetSiteEventCursor(deleted site) = (_, %v, %v), want (_, false, nil)", ok, err)
	}

	// 其他站点的事件与游标不受影响，级联只删本站点数据。
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events WHERE site_id = ?`, siteB.ID); got != 1 {
		t.Fatalf("site_events rows for remaining site = %d, want 1", got)
	}
	if nextSince, ok, err := st.GetSiteEventCursor(ctx, siteB.ID); err != nil || !ok || nextSince != cursorAt {
		t.Fatalf("GetSiteEventCursor(remaining site) = (%q, %v, %v), want (%q, true, nil)",
			nextSince, ok, err, cursorAt)
	}

	// 全部站点删除后两张表清空。
	if _, err := st.DB().ExecContext(ctx, `DELETE FROM sites`); err != nil {
		t.Fatalf("delete all sites: %v", err)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_events`); got != 0 {
		t.Fatalf("site_events rows after deleting all sites = %d, want 0", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_event_cursors`); got != 0 {
		t.Fatalf("site_event_cursors rows after deleting all sites = %d, want 0", got)
	}
}

// siteEventTimeAt 返回 base 之后 offset 秒的数据库时间文本（UTC ISO-8601 毫秒精度）。
func siteEventTimeAt(base time.Time, offset int) string {
	return base.Add(time.Duration(offset) * time.Second).Format(timestampLayout)
}

// mustInsertSiteEvent 插入一条测试事件，失败即终止当前测试。
func mustInsertSiteEvent(t *testing.T, st *Store, siteID int64, eventID, occurredAt string) {
	t.Helper()
	inserted, err := st.InsertSiteEvent(context.Background(), InsertSiteEventInput{
		EventID:    eventID,
		SiteID:     siteID,
		EventType:  "comment.pending",
		ObjectType: "comment",
		ObjectID:   "1",
		OccurredAt: occurredAt,
		Summary:    "摘要 " + eventID,
		ReceivedAt: occurredAt,
	})
	if err != nil {
		t.Fatalf("InsertSiteEvent(%q) error = %v", eventID, err)
	}
	if !inserted {
		t.Fatalf("InsertSiteEvent(%q) inserted = false, want true", eventID)
	}
}

// siteEventCursorUpdatedAt 读取已持久化游标的 updated_at，用于断言 upsert 刷新了时间列。
func siteEventCursorUpdatedAt(t *testing.T, st *Store, siteID int64) string {
	t.Helper()
	var updatedAt string
	if err := st.DB().QueryRow(
		`SELECT updated_at FROM site_event_cursors WHERE site_id = ?`, siteID,
	).Scan(&updatedAt); err != nil {
		t.Fatalf("read site_event_cursors.updated_at: %v", err)
	}
	return updatedAt
}

// eventIDs 提取事件 id 列表，用于失败信息中展示实际顺序。
func eventIDs(events []SiteEvent) []string {
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.EventID)
	}
	return ids
}
