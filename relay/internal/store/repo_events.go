package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 站点事件与游标的仓储层，对应 migrations/0003_site_events.sql 的
// site_events（按 event_id 去重的事件摘要）与 site_event_cursors（每站点 next_since）。
//
// 业务背景见 docs/api-reference.md 4.15 与 docs/adr/0003-relay-outbound-polling.md：
// Relay 主动轮询插件 /events，插件不保证恰好一次投递，因此本层提供两条不变量：
//   - event_id 是插件生成的标识，重复投递靠主键约束去重，已落库摘要不被覆盖
//     （ADR-0003 决策 4：不能按时间裁剪或假定恰好一次）；
//   - next_since 按 site_id 隔离保存，只由调用方在事件落库后前移
//     （ADR-0003 决策 3：请求成功但落库失败时不得前移）。
//
// 保留期清理（按 received_at / occurred_at 定期删除）不在本层实现：表结构已为
// 全表时间清理建好 idx_site_events_occurred_at，删除动作由运维脚本或独立清理任务
// 负责，避免仓储层夹带保留策略配置（migrations/0003_site_events.sql 的注释同样如此约定）。

const (
	// defaultSiteEventLimit 是 ListSiteEvents 未显式指定 limit 时返回的事件条数。
	defaultSiteEventLimit = 20
	// maxSiteEventLimit 是 ListSiteEvents 的返回上限：防止误传超大 limit 一次性
	// 把整表读进内存（事件表只保留摘要，但长期运行后行数仍会增长）。
	maxSiteEventLimit = 200
)

// siteEventColumns 是 site_events 表的读取列列表，顺序与 scanSiteEvent 的扫描顺序一致。
const siteEventColumns = `event_id, site_id, event_type, object_type, object_id, occurred_at, summary, received_at`

// SiteEvent 是插件 /events 返回并落库的一条事件（只存标识与摘要，不存正文）。
//
// ObjectType / ObjectID 对应表的可空列，NULL 读出为空字符串：事件体不是业务对象
// 本身，Relay 需要详情时再调用对应资源端点（docs/api-reference.md 4.15）。
type SiteEvent struct {
	EventID    string
	SiteID     int64
	EventType  string
	ObjectType string
	ObjectID   string
	OccurredAt string
	Summary    string
	ReceivedAt string
}

// InsertSiteEventInput 是插入一条站点事件的入参。
//
// 时间均由调用方以 UTC ISO-8601 字符串传入（沿用 timestampLayout）；ReceivedAt
// 为空时由 InsertSiteEvent 用当前时间补齐。隐私约束：Summary 只放可展示的摘要，
// 禁止传入事件正文或评论作者信息。
type InsertSiteEventInput struct {
	EventID    string
	SiteID     int64
	EventType  string
	ObjectType string
	ObjectID   string
	OccurredAt string
	Summary    string
	ReceivedAt string
}

// GetSiteEventCursor 返回该站点已持久化的 next_since；没有记录时 ok=false。
//
// 「没有记录」与「有记录但值为空」语义不同，因此不用空字符串表达缺失：
// 新站点、或站点从未成功拉到过事件时，调用方应使用插件回溯窗口的起点作为兜底。
func (s *Store) GetSiteEventCursor(ctx context.Context, siteID int64) (nextSince string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT next_since FROM site_event_cursors WHERE site_id = ?`,
		siteID,
	).Scan(&nextSince)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: get site event cursor: %w", err)
	}
	return nextSince, true, nil
}

// SaveSiteEventCursor 幂等写入/更新游标（按 site_id upsert，updated_at=调用方传入时间）。
//
// 以 site_id 为主键 upsert：同一站点重复调用只更新 next_since 与 updated_at，
// 不产生重复行。updated_at 由调用方传入，便于轮询批次内复用同一时间戳并与审计
// 记录对齐；不使用数据库默认值，避免读写两侧时间来源不一致。
//
// 调用方必须在事件落库成功之后再调用本方法（ADR-0003 决策 3）；
// 站点不存在时写入会被外键拒绝，避免出现孤儿游标。
func (s *Store) SaveSiteEventCursor(ctx context.Context, siteID int64, nextSince, updatedAt string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_event_cursors (site_id, next_since, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT (site_id) DO UPDATE SET
		     next_since = excluded.next_since,
		     updated_at = excluded.updated_at`,
		siteID, nextSince, updatedAt,
	)
	if err != nil {
		return fmt.Errorf("store: save site event cursor: %w", err)
	}
	return nil
}

// InsertSiteEvent 按 event_id 去重插入：已存在返回 (false, nil) 且不报错。
//
// ON CONFLICT(event_id) DO NOTHING + RowsAffected 判定：重复投递不会覆盖已落库的
// 摘要与时间（插件摘要可能是人工审核后的文案，重复投递不应回退），也不会产生重复行。
// 调用方据 inserted 决定是否前移游标与累加去重计数。
//
// 其他错误（外键失败、event_type 为空写 NULL 违反 NOT NULL 等）照常返回，
// 由调用方计入失败轮询；此时不得前移游标。
func (s *Store) InsertSiteEvent(ctx context.Context, in InsertSiteEventInput) (inserted bool, err error) {
	// received_at 列有数据库默认值，但显式传空字符串会覆盖默认值落成非法时间文本，
	// 因此空值在这里补成当前时间；occurred_at 是事件语义时间，必须由调用方给出，
	// 不做猜测性兜底（猜错会直接破坏按时间倒序与游标语义）。
	receivedAt := in.ReceivedAt
	if receivedAt == "" {
		receivedAt = nowTimestamp()
	}

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO site_events
		     (event_id, site_id, event_type, object_type, object_id, occurred_at, summary, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (event_id) DO NOTHING`,
		in.EventID, in.SiteID, in.EventType,
		nullableString(in.ObjectType), nullableString(in.ObjectID),
		in.OccurredAt, in.Summary, receivedAt,
	)
	if err != nil {
		return false, fmt.Errorf("store: insert site event: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: insert site event: %w", err)
	}
	return affected > 0, nil
}

// ListSiteEvents 按 occurred_at 倒序返回最近事件（limit<=0 用 20，最大 200）。
//
// 倒序用于「最近发生了什么」类排障与展示；需要按时间前移游标时应以事件自身
// occurred_at 为准，而不是依赖本方法的返回顺序。
//
// occurred_at 相同时（同秒并列，ADR-0003 明确存在）以 event_id 升序作为确定性次序，
// 避免同一份数据多次查询顺序漂移。这里不做站点过滤：调用方按 SiteID 自行分组，
// 需要单站点回溯时再按 site_id 过滤（表上已有 idx_site_events_site_occurred_at）。
//
// 空结果返回非 nil 空切片，调用方可直接 range。
func (s *Store) ListSiteEvents(ctx context.Context, limit int) ([]SiteEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+siteEventColumns+`
		   FROM site_events
		  ORDER BY occurred_at DESC, event_id ASC
		  LIMIT ?`,
		normalizeSiteEventLimit(limit),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list site events: %w", err)
	}
	defer rows.Close()

	events := make([]SiteEvent, 0)
	for rows.Next() {
		event, err := scanSiteEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list site events: %w", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list site events: %w", err)
	}
	return events, nil
}

// normalizeSiteEventLimit 归一化返回条数：非正数取默认值，超过上限截断。
func normalizeSiteEventLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultSiteEventLimit
	case limit > maxSiteEventLimit:
		return maxSiteEventLimit
	default:
		return limit
	}
}

// scanSiteEvent 把一行 site_events 记录扫描为 SiteEvent。
// object_type / object_id 是 NULL 列的来源，因此先读进 sql.NullString 再降级为空字符串。
func scanSiteEvent(scanner rowScanner) (SiteEvent, error) {
	var (
		event   SiteEvent
		objType sql.NullString
		objID   sql.NullString
	)
	if err := scanner.Scan(
		&event.EventID, &event.SiteID, &event.EventType,
		&objType, &objID,
		&event.OccurredAt, &event.Summary, &event.ReceivedAt,
	); err != nil {
		return SiteEvent{}, err
	}
	event.ObjectType = objType.String
	event.ObjectID = objID.String
	return event, nil
}

// ListSiteEventsForSite 返回单站点的最近事件（倒序）。
func (s *Store) ListSiteEventsForSite(ctx context.Context, siteID int64, limit int) ([]SiteEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+siteEventColumns+`
		   FROM site_events
		  WHERE site_id = ?
		  ORDER BY occurred_at DESC, event_id ASC
		  LIMIT ?`,
		siteID, normalizeSiteEventLimit(limit),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list site events: %w", err)
	}
	defer rows.Close()
	events := make([]SiteEvent, 0)
	for rows.Next() {
		event, err := scanSiteEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list site events: %w", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list site events: %w", err)
	}
	return events, nil
}
