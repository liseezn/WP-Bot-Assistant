package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func TestCreateUserAndGetUser(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	created, err := st.CreateUser(ctx, "Alice")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if created.ID <= 0 {
		t.Fatalf("CreateUser() ID = %d, want positive", created.ID)
	}
	if created.DisplayName != "Alice" {
		t.Fatalf("DisplayName = %q, want Alice", created.DisplayName)
	}
	if created.Status != userStatusActive {
		t.Fatalf("Status = %q, want %q", created.Status, userStatusActive)
	}
	requireTimestamp(t, "created_at", created.CreatedAt)
	requireTimestamp(t, "updated_at", created.UpdatedAt)

	got, err := st.GetUser(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetUser() error = %v", err)
	}
	if got != created {
		t.Fatalf("GetUser() = %+v, want %+v", got, created)
	}

	// 不存在的 id 必须能通过 errors.Is(sql.ErrNoRows) 识别，便于上层区分「未找到」与数据库故障。
	_, err = st.GetUser(ctx, created.ID+9999)
	if err == nil {
		t.Fatal("GetUser() error = nil, want error for unknown user")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetUser() error = %v, want errors.Is(err, sql.ErrNoRows)", err)
	}
	if !strings.Contains(err.Error(), "store: get user") {
		t.Fatalf("GetUser() error = %v, want operation context", err)
	}
}

func TestCreateUserAllowsDuplicateDisplayNames(t *testing.T) {
	st := openMigratedStore(t)

	first := mustCreateUser(t, st, "same-name")
	second := mustCreateUser(t, st, "same-name")
	if first.ID == second.ID {
		t.Fatalf("two users share ID %d, want distinct rows", first.ID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM users`); got != 2 {
		t.Fatalf("users rows = %d, want 2", got)
	}
}
