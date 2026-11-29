package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// errInvalidMetadataJSON 表示审计元数据不是合法 JSON。
// 审计只追加不改写，坏数据一旦落库无法修复，因此在写入前拒绝。
var errInvalidMetadataJSON = errors.New("metadata_json is not valid JSON")

// AppendAudit 追加一条安全/操作审计记录。
//
// 审计表只 INSERT、不 UPDATE/DELETE（V1.0 由应用层与数据库文件权限约束）。
// MetadataJSON 为空时写 "{}"；非空时必须通过 json.Valid 校验，避免落库坏数据。
// 禁止在元数据中写入凭据、Authorization 头、完整消息正文或完整原始报文。
func (s *Store) AppendAudit(ctx context.Context, in AuditInput) error {
	metadata := strings.TrimSpace(in.MetadataJSON)
	if metadata == "" {
		metadata = "{}"
	}
	if !json.Valid([]byte(metadata)) {
		return fmt.Errorf("store: append audit: %w", errInvalidMetadataJSON)
	}

	now := nowTimestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_events
		     (actor_type, actor_id, principal_id, site_id, task_id, confirmation_id,
		      target_type, target_id, event_type, result, error_code, request_id,
		      metadata_json, occurred_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ActorType,
		int64Value(in.ActorID),
		int64Value(in.PrincipalID),
		int64Value(in.SiteID),
		int64Value(in.TaskID),
		int64Value(in.ConfirmationID),
		stringValue(in.TargetType),
		stringValue(in.TargetID),
		in.EventType,
		in.Result,
		stringValue(in.ErrorCode),
		stringValue(in.RequestID),
		metadata,
		now,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: append audit: %w", err)
	}
	return nil
}
