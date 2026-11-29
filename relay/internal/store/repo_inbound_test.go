package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestRecordInboundDeduplicates(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	account := mustEnsureChannelAccount(t, st, "ilink", "acct-inbound")

	input := RecordInboundInput{
		ChannelAccountID:  account.ID,
		ExternalMessageID: "msg-1",
		ExternalUserID:    "wx-1",
		MessageType:       "text",
		PayloadSHA256:     strings.Repeat("a", 64),
		DedupExpiresAt:    time.Now().UTC().Add(24 * time.Hour).Format(timestampLayout),
	}

	firstID, duplicate, err := st.RecordInbound(ctx, input)
	if err != nil {
		t.Fatalf("first RecordInbound() error = %v", err)
	}
	if duplicate {
		t.Fatal("first RecordInbound() duplicate = true, want false")
	}
	if firstID <= 0 {
		t.Fatalf("first RecordInbound() id = %d, want positive", firstID)
	}

	// 同 (channel_account_id, external_message_id) 的重复投递返回已有行 id。
	secondID, duplicate, err := st.RecordInbound(ctx, input)
	if err != nil {
		t.Fatalf("second RecordInbound() error = %v", err)
	}
	if !duplicate {
		t.Fatal("second RecordInbound() duplicate = false, want true")
	}
	if secondID != firstID {
		t.Fatalf("second RecordInbound() id = %d, want %d", secondID, firstID)
	}

	if got := countRows(t, st, `SELECT COUNT(*) FROM inbound_messages`); got != 1 {
		t.Fatalf("inbound_messages rows = %d, want 1 after duplicate delivery", got)
	}

	var (
		status     string
		errorCode  sql.NullString
		receivedAt string
	)
	if err := st.DB().QueryRowContext(ctx,
		`SELECT processing_status, error_code, received_at FROM inbound_messages WHERE id = ?`, firstID,
	).Scan(&status, &errorCode, &receivedAt); err != nil {
		t.Fatalf("read inbound message: %v", err)
	}
	if status != InboundStatusReceived {
		t.Fatalf("processing_status = %q, want %q", status, InboundStatusReceived)
	}
	if errorCode.Valid {
		t.Fatalf("error_code = %q, want NULL on first insert", errorCode.String)
	}
	requireTimestamp(t, "received_at", receivedAt)

	// 同账号的新消息必须插入新行，不能误判为重复。
	input.ExternalMessageID = "msg-2"
	otherID, duplicate, err := st.RecordInbound(ctx, input)
	if err != nil {
		t.Fatalf("RecordInbound(msg-2) error = %v", err)
	}
	if duplicate {
		t.Fatal("RecordInbound(msg-2) duplicate = true, want false")
	}
	if otherID == firstID {
		t.Fatalf("RecordInbound(msg-2) id = %d, want distinct from %d", otherID, firstID)
	}

	// 非法通道账号受外键约束保护，必须报错。
	bad := input
	bad.ChannelAccountID = 999999
	if _, _, err := st.RecordInbound(ctx, bad); err == nil {
		t.Fatal("RecordInbound() error = nil, want FOREIGN KEY error for unknown channel account")
	}
}

func TestMarkInboundStatusTransitions(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	account := mustEnsureChannelAccount(t, st, "ilink", "acct-status")
	id, _, err := st.RecordInbound(ctx, RecordInboundInput{
		ChannelAccountID:  account.ID,
		ExternalMessageID: "msg-status",
		ExternalUserID:    "wx-1",
		MessageType:       "text",
		PayloadSHA256:     strings.Repeat("b", 64),
		DedupExpiresAt:    time.Now().UTC().Add(24 * time.Hour).Format(timestampLayout),
	})
	if err != nil {
		t.Fatalf("RecordInbound() error = %v", err)
	}

	readStatus := func() (string, sql.NullString) {
		t.Helper()
		var (
			status    string
			errorCode sql.NullString
		)
		if err := st.DB().QueryRowContext(ctx,
			`SELECT processing_status, error_code FROM inbound_messages WHERE id = ?`, id,
		).Scan(&status, &errorCode); err != nil {
			t.Fatalf("read inbound status: %v", err)
		}
		return status, errorCode
	}

	if err := st.MarkInboundProcessed(ctx, id); err != nil {
		t.Fatalf("MarkInboundProcessed() error = %v", err)
	}
	status, errorCode := readStatus()
	if status != InboundStatusProcessed {
		t.Fatalf("processing_status = %q, want %q", status, InboundStatusProcessed)
	}
	if errorCode.Valid {
		t.Fatalf("error_code = %q, want NULL after success", errorCode.String)
	}

	if err := st.MarkInboundFailed(ctx, id, "INBOUND_PARSE_FAILED"); err != nil {
		t.Fatalf("MarkInboundFailed() error = %v", err)
	}
	status, errorCode = readStatus()
	if status != InboundStatusFailed {
		t.Fatalf("processing_status = %q, want %q", status, InboundStatusFailed)
	}
	if !errorCode.Valid || errorCode.String != "INBOUND_PARSE_FAILED" {
		t.Fatalf("error_code = %v, want INBOUND_PARSE_FAILED", errorCode)
	}

	// 从 failed 重新处理成功时必须清空上一次的错误码。
	if err := st.MarkInboundProcessed(ctx, id); err != nil {
		t.Fatalf("MarkInboundProcessed() after failure error = %v", err)
	}
	status, errorCode = readStatus()
	if status != InboundStatusProcessed {
		t.Fatalf("processing_status = %q, want %q", status, InboundStatusProcessed)
	}
	if errorCode.Valid {
		t.Fatalf("error_code = %q, want NULL after success", errorCode.String)
	}

	// 目标行不存在时报错，避免调用方误以为更新成功。
	if err := st.MarkInboundProcessed(ctx, id+9999); err == nil {
		t.Fatal("MarkInboundProcessed(unknown id) error = nil, want error")
	}
	if err := st.MarkInboundFailed(ctx, id+9999, "INBOUND_PARSE_FAILED"); err == nil {
		t.Fatal("MarkInboundFailed(unknown id) error = nil, want error")
	}
}
