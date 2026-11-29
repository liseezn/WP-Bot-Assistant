package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestAppendAudit(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "Auditor")
	account := mustEnsureChannelAccount(t, st, "ilink", "acct-audit")
	principal, err := st.BindPrincipal(ctx, account.ID, "wx-audit", user.ID)
	if err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}
	site := mustCreateSite(t, st, "https://audit.example", "Audit")

	requestID := "req-audit-1"
	if err := st.AppendAudit(ctx, AuditInput{
		ActorType:   "principal",
		ActorID:     ptr(principal.ID),
		PrincipalID: ptr(principal.ID),
		SiteID:      ptr(site.ID),
		TargetType:  ptr("post"),
		TargetID:    ptr("42"),
		EventType:   "post.publish.requested",
		Result:      AuditResultSuccess,
		RequestID:   ptr(requestID),
	}); err != nil {
		t.Fatalf("AppendAudit() error = %v", err)
	}

	var (
		actorType      string
		actorID        sql.NullInt64
		principalID    sql.NullInt64
		siteID         sql.NullInt64
		taskID         sql.NullInt64
		confirmationID sql.NullInt64
		targetType     sql.NullString
		targetID       sql.NullString
		eventType      sql.NullString
		result         string
		errorCode      sql.NullString
		gotRequestID   sql.NullString
		metadataJSON   string
		occurredAt     string
		createdAt      string
	)
	if err := st.DB().QueryRowContext(ctx,
		`SELECT actor_type, actor_id, principal_id, site_id, task_id, confirmation_id,
		        target_type, target_id, event_type, result, error_code, request_id,
		        metadata_json, occurred_at, created_at
		   FROM audit_events
		  WHERE request_id = ?`, requestID,
	).Scan(
		&actorType, &actorID, &principalID, &siteID, &taskID, &confirmationID,
		&targetType, &targetID, &eventType, &result, &errorCode, &gotRequestID,
		&metadataJSON, &occurredAt, &createdAt,
	); err != nil {
		t.Fatalf("read audit event: %v", err)
	}

	if actorType != "principal" {
		t.Fatalf("actor_type = %q, want principal", actorType)
	}
	if !actorID.Valid || actorID.Int64 != principal.ID {
		t.Fatalf("actor_id = %v, want %d", actorID, principal.ID)
	}
	if !principalID.Valid || principalID.Int64 != principal.ID {
		t.Fatalf("principal_id = %v, want %d", principalID, principal.ID)
	}
	if !siteID.Valid || siteID.Int64 != site.ID {
		t.Fatalf("site_id = %v, want %d", siteID, site.ID)
	}
	if taskID.Valid || confirmationID.Valid {
		t.Fatalf("task_id/confirmation_id = (%v, %v), want NULL", taskID, confirmationID)
	}
	if !targetType.Valid || targetType.String != "post" {
		t.Fatalf("target_type = %v, want post", targetType)
	}
	if !targetID.Valid || targetID.String != "42" {
		t.Fatalf("target_id = %v, want 42", targetID)
	}
	if !eventType.Valid || eventType.String != "post.publish.requested" {
		t.Fatalf("event_type = %v, want post.publish.requested", eventType)
	}
	if result != AuditResultSuccess {
		t.Fatalf("result = %q, want %q", result, AuditResultSuccess)
	}
	if errorCode.Valid {
		t.Fatalf("error_code = %q, want NULL", errorCode.String)
	}
	if !gotRequestID.Valid || gotRequestID.String != requestID {
		t.Fatalf("request_id = %v, want %s", gotRequestID, requestID)
	}
	// MetadataJSON 为空时写 "{}"。
	if metadataJSON != "{}" {
		t.Fatalf("metadata_json = %q, want {}", metadataJSON)
	}
	requireTimestamp(t, "occurred_at", occurredAt)
	requireTimestamp(t, "created_at", createdAt)

	// 合法元数据原样写入。
	if err := st.AppendAudit(ctx, AuditInput{
		ActorType:    "system",
		EventType:    "site.health.checked",
		Result:       AuditResultDenied,
		MetadataJSON: `{"error_code":"WP_HEALTH_TIMEOUT"}`,
	}); err != nil {
		t.Fatalf("AppendAudit(with metadata) error = %v", err)
	}
	var gotMetadata string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT metadata_json FROM audit_events ORDER BY id DESC LIMIT 1`,
	).Scan(&gotMetadata); err != nil {
		t.Fatalf("read latest audit metadata: %v", err)
	}
	if gotMetadata != `{"error_code":"WP_HEALTH_TIMEOUT"}` {
		t.Fatalf("metadata_json = %q, want the supplied JSON", gotMetadata)
	}

	// 非法 JSON 必须报错且不落库。
	before := countRows(t, st, `SELECT COUNT(*) FROM audit_events`)
	err = st.AppendAudit(ctx, AuditInput{
		ActorType:    "system",
		EventType:    "test.invalid_metadata",
		Result:       AuditResultFailure,
		MetadataJSON: `{"broken":`,
	})
	if err == nil {
		t.Fatal("AppendAudit(invalid metadata) error = nil, want error")
	}
	if !errors.Is(err, errInvalidMetadataJSON) {
		t.Fatalf("AppendAudit(invalid metadata) error = %v, want errInvalidMetadataJSON", err)
	}
	after := countRows(t, st, `SELECT COUNT(*) FROM audit_events`)
	if after != before {
		t.Fatalf("audit_events rows = %d after invalid metadata, want unchanged %d", after, before)
	}
}
