package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// mustCreatePrincipal 创建一个可用于确认流程的 principal（用户 + 通道账号 + 绑定关系）。
func mustCreatePrincipal(t *testing.T, st *Store, externalUserID string) Principal {
	t.Helper()
	user := mustCreateUser(t, st, "ConfirmUser-"+externalUserID)
	account := mustEnsureChannelAccount(t, st, "ilink", "confirm-acct-"+externalUserID)
	principal, err := st.BindPrincipal(context.Background(), account.ID, externalUserID, user.ID)
	if err != nil {
		t.Fatalf("BindPrincipal(%q) error = %v", externalUserID, err)
	}
	return principal
}

// newConfirmationInput 构造一个测试用待确认记录入参（动作固定为发布文章）。
func newConfirmationInput(
	principal Principal,
	site Site,
	code, idempotencyKey, payloadHash, expiresAt string,
) CreateConfirmationInput {
	return CreateConfirmationInput{
		PrincipalID:          principal.ID,
		RelayUserID:          principal.UserID,
		SiteID:               site.ID,
		ActionType:           "post.publish",
		TargetType:           "post",
		TargetID:             "42",
		CanonicalPayloadHash: payloadHash,
		PayloadJSON:          `{"post_id":42,"status":"publish"}`,
		Summary:              "发布文章 42（当前状态：draft）",
		ConfirmationCode:     code,
		ExpiresAt:            expiresAt,
		IdempotencyKey:       idempotencyKey,
	}
}

// mustCreateConfirmation 创建测试确认记录，失败即终止当前测试。
func mustCreateConfirmation(t *testing.T, st *Store, in CreateConfirmationInput) Confirmation {
	t.Helper()
	confirmation, err := st.CreateConfirmation(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateConfirmation(code=%q) error = %v", in.ConfirmationCode, err)
	}
	return confirmation
}

// consumeInput 构造「消费确认并创建任务」的入参。
func consumeInput(confirmation Confirmation, now, payloadHash string, task CreateTaskInput) ConsumeConfirmationInput {
	return ConsumeConfirmationInput{
		ConfirmationID: confirmation.ID,
		PrincipalID:    confirmation.PrincipalID,
		SiteID:         confirmation.SiteID,
		PayloadHash:    payloadHash,
		Now:            now,
		Task:           task,
	}
}

// mustConfirmationState 直接查库读取确认的状态、消费时间与任务引用，用于断言落库结果。
func mustConfirmationState(t *testing.T, st *Store, id int64) (status string, consumedAt *string, taskID *int64) {
	t.Helper()
	var (
		consumed sql.NullString
		task     sql.NullInt64
	)
	if err := st.DB().QueryRow(
		`SELECT status, consumed_at, task_id FROM confirmations WHERE id = ?`, id,
	).Scan(&status, &consumed, &task); err != nil {
		t.Fatalf("query confirmation %d: %v", id, err)
	}
	if consumed.Valid {
		value := consumed.String
		consumedAt = &value
	}
	if task.Valid {
		value := task.Int64
		taskID = &value
	}
	return status, consumedAt, taskID
}

func TestCreateConfirmationStoresPendingConfirmation(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "create-wx")
	site := mustCreateSite(t, st, "https://confirmation.example", "Confirmation")

	hash := strings.Repeat("a", 64)
	expiresAt := "2026-11-29T07:05:00.000Z"
	in := newConfirmationInput(principal, site, "100001", "idem-conf-1", hash, expiresAt)

	confirmation, err := st.CreateConfirmation(ctx, in)
	if err != nil {
		t.Fatalf("CreateConfirmation() error = %v", err)
	}
	if confirmation.ID <= 0 {
		t.Fatalf("ID = %d, want positive", confirmation.ID)
	}
	if confirmation.PrincipalID != principal.ID || confirmation.RelayUserID != principal.UserID ||
		confirmation.SiteID != site.ID {
		t.Fatalf("confirmation refs = (%d, %d, %d), want principal %d user %d site %d",
			confirmation.PrincipalID, confirmation.RelayUserID, confirmation.SiteID,
			principal.ID, principal.UserID, site.ID)
	}
	if confirmation.ActionType != in.ActionType || confirmation.TargetType != in.TargetType ||
		confirmation.TargetID != in.TargetID {
		t.Fatalf("action/target = (%q, %q, %q), want (%q, %q, %q)",
			confirmation.ActionType, confirmation.TargetType, confirmation.TargetID,
			in.ActionType, in.TargetType, in.TargetID)
	}
	if confirmation.CanonicalPayloadHash != hash {
		t.Fatalf("CanonicalPayloadHash = %q, want %q", confirmation.CanonicalPayloadHash, hash)
	}
	if confirmation.PayloadJSON != in.PayloadJSON {
		t.Fatalf("PayloadJSON = %q, want %q", confirmation.PayloadJSON, in.PayloadJSON)
	}
	if confirmation.Summary != in.Summary {
		t.Fatalf("Summary = %q, want %q", confirmation.Summary, in.Summary)
	}
	if confirmation.ConfirmationCode != in.ConfirmationCode {
		t.Fatalf("ConfirmationCode = %q, want %q", confirmation.ConfirmationCode, in.ConfirmationCode)
	}
	if confirmation.Status != ConfirmationStatusPendingConfirmation {
		t.Fatalf("Status = %q, want %q", confirmation.Status, ConfirmationStatusPendingConfirmation)
	}
	if confirmation.ExpiresAt != expiresAt {
		t.Fatalf("ExpiresAt = %q, want %q", confirmation.ExpiresAt, expiresAt)
	}
	if confirmation.IdempotencyKey != in.IdempotencyKey {
		t.Fatalf("IdempotencyKey = %q, want %q", confirmation.IdempotencyKey, in.IdempotencyKey)
	}
	if confirmation.TaskID != nil {
		t.Fatalf("TaskID = %v, want nil before consumption", *confirmation.TaskID)
	}
	if confirmation.ConsumedAt != nil {
		t.Fatalf("ConsumedAt = %v, want nil before consumption", *confirmation.ConsumedAt)
	}
	requireTimestamp(t, "created_at", confirmation.CreatedAt)
	requireTimestamp(t, "updated_at", confirmation.UpdatedAt)
	if got := countRows(t, st, `SELECT COUNT(*) FROM confirmations`); got != 1 {
		t.Fatalf("confirmations rows = %d, want 1", got)
	}

	// confirmation_code 唯一：重复确认码必须报错，且不得写出第二行。
	duplicate := newConfirmationInput(principal, site, "100001", "idem-conf-2", hash, expiresAt)
	if _, err := st.CreateConfirmation(ctx, duplicate); err == nil {
		t.Fatal("CreateConfirmation(duplicate code) error = nil, want error")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM confirmations`); got != 1 {
		t.Fatalf("confirmations rows after duplicate code = %d, want 1", got)
	}

	// 未提供参数体时写 '{}'（与 0001_init.sql 的列默认值语义一致）。
	blank := newConfirmationInput(principal, site, "100002", "idem-conf-3", hash, expiresAt)
	blank.PayloadJSON = ""
	blankConfirmation := mustCreateConfirmation(t, st, blank)
	if blankConfirmation.PayloadJSON != "{}" {
		t.Fatalf("PayloadJSON = %q, want {} when input is empty", blankConfirmation.PayloadJSON)
	}
}

func TestFindPendingConfirmationByCode(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "find-wx")
	other := mustCreatePrincipal(t, st, "find-other")
	site := mustCreateSite(t, st, "https://find.example", "Find")
	otherSite := mustCreateSite(t, st, "https://find-other.example", "FindOther")

	hash := strings.Repeat("a", 64)
	expiresAt := "2026-11-29T08:00:00.000Z"
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "246810", "idem-find-1", hash, expiresAt))

	found, ok, err := st.FindPendingConfirmationByCode(ctx, principal.ID, site.ID, "246810")
	if err != nil {
		t.Fatalf("FindPendingConfirmationByCode() error = %v", err)
	}
	if !ok {
		t.Fatal("FindPendingConfirmationByCode() found = false, want true")
	}
	if found.ID != confirmation.ID || found.ConfirmationCode != "246810" {
		t.Fatalf("found confirmation = %+v, want id %d code 246810", found, confirmation.ID)
	}

	// 确认码错误、主体不匹配、站点不匹配都按「未命中」处理（默认拒绝）。
	if _, ok, err := st.FindPendingConfirmationByCode(ctx, principal.ID, site.ID, "000000"); err != nil || ok {
		t.Fatalf("FindPendingConfirmationByCode(wrong code) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if _, ok, err := st.FindPendingConfirmationByCode(ctx, other.ID, site.ID, "246810"); err != nil || ok {
		t.Fatalf("FindPendingConfirmationByCode(other principal) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if _, ok, err := st.FindPendingConfirmationByCode(ctx, principal.ID, otherSite.ID, "246810"); err != nil || ok {
		t.Fatalf("FindPendingConfirmationByCode(other site) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// 消费后状态不再是 pending_confirmation，必须查不到。
	now := "2026-11-29T07:00:00.000Z"
	taskIn := newTaskInput(site.ID, principal.UserID, "find-consume-1", hash)
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx, consumeInput(confirmation, now, hash, taskIn)); err != nil {
		t.Fatalf("ConsumeConfirmationAndCreateTask() error = %v", err)
	}
	if _, ok, err := st.FindPendingConfirmationByCode(ctx, principal.ID, site.ID, "246810"); err != nil || ok {
		t.Fatalf("FindPendingConfirmationByCode(consumed) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestListPendingConfirmationsOrdersAndEmpty(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "list-wx")
	other := mustCreatePrincipal(t, st, "list-other")
	site := mustCreateSite(t, st, "https://pending.example", "Pending")
	otherSite := mustCreateSite(t, st, "https://pending-other.example", "PendingOther")

	hash := strings.Repeat("a", 64)
	expiresAt := "2030-01-01T00:00:00.000Z"
	first := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "111111", "idem-list-1", hash, expiresAt))
	cancelled := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "222222", "idem-list-2", hash, expiresAt))
	third := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "333333", "idem-list-3", hash, expiresAt))

	if err := st.CancelConfirmation(ctx, cancelled.ID); err != nil {
		t.Fatalf("CancelConfirmation() error = %v", err)
	}

	pending, err := st.ListPendingConfirmations(ctx, principal.ID, site.ID)
	if err != nil {
		t.Fatalf("ListPendingConfirmations() error = %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("ListPendingConfirmations() len = %d, want 2", len(pending))
	}
	if pending[0].ID != first.ID || pending[1].ID != third.ID {
		t.Fatalf("ListPendingConfirmations() ids = [%d, %d], want [%d, %d] in ascending order",
			pending[0].ID, pending[1].ID, first.ID, third.ID)
	}
	for _, confirmation := range pending {
		if confirmation.Status != ConfirmationStatusPendingConfirmation {
			t.Fatalf("pending confirmation %d Status = %q, want %q",
				confirmation.ID, confirmation.Status, ConfirmationStatusPendingConfirmation)
		}
	}

	// 其他主体或站点：非 nil 空切片。
	emptyOther, err := st.ListPendingConfirmations(ctx, other.ID, site.ID)
	if err != nil {
		t.Fatalf("ListPendingConfirmations(other principal) error = %v", err)
	}
	if emptyOther == nil || len(emptyOther) != 0 {
		t.Fatalf("ListPendingConfirmations(other principal) = %#v, want non-nil empty slice", emptyOther)
	}
	emptySite, err := st.ListPendingConfirmations(ctx, principal.ID, otherSite.ID)
	if err != nil {
		t.Fatalf("ListPendingConfirmations(other site) error = %v", err)
	}
	if emptySite == nil || len(emptySite) != 0 {
		t.Fatalf("ListPendingConfirmations(other site) = %#v, want non-nil empty slice", emptySite)
	}
}

func TestConsumeConfirmationAndCreateTask(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "consume-wx")
	other := mustCreatePrincipal(t, st, "consume-other")
	site := mustCreateSite(t, st, "https://consume.example", "Consume")

	hash := strings.Repeat("a", 64)
	now := "2026-11-29T07:00:00.000Z"
	expiresAt := "2026-11-29T08:00:00.000Z"
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "400001", "idem-consume-1", hash, expiresAt))

	taskIn := newTaskInput(site.ID, principal.UserID, "consume-task-1", hash)
	taskIn.MaxAttempts = 5

	// 主体作用域不匹配：按不存在处理，且不得改变确认状态。
	wrongScope := consumeInput(confirmation, now, hash, taskIn)
	wrongScope.PrincipalID = other.ID
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx, wrongScope); !errors.Is(err, ErrConfirmationNotFound) {
		t.Fatalf("ConsumeConfirmationAndCreateTask(wrong principal) error = %v, want ErrConfirmationNotFound", err)
	}
	if status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID); status != ConfirmationStatusPendingConfirmation ||
		consumedAt != nil || taskID != nil {
		t.Fatalf("confirmation after wrong scope = (%q, %v, %v), want pending", status, consumedAt, taskID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 0 {
		t.Fatalf("tasks rows after rejected consume = %d, want 0", got)
	}

	task, err := st.ConsumeConfirmationAndCreateTask(ctx, consumeInput(confirmation, now, hash, taskIn))
	if err != nil {
		t.Fatalf("ConsumeConfirmationAndCreateTask() error = %v", err)
	}
	if task.ID <= 0 {
		t.Fatalf("task ID = %d, want positive", task.ID)
	}
	if task.Status != TaskStatusQueued {
		t.Fatalf("task Status = %q, want %q", task.Status, TaskStatusQueued)
	}
	if task.ConfirmationID == nil || *task.ConfirmationID != confirmation.ID {
		t.Fatalf("task ConfirmationID = %v, want %d", task.ConfirmationID, confirmation.ID)
	}
	if task.SiteID != site.ID || task.UserID != principal.UserID || task.Action != taskIn.Action {
		t.Fatalf("task refs = (%d, %d, %q), want (%d, %d, %q)",
			task.SiteID, task.UserID, task.Action, site.ID, principal.UserID, taskIn.Action)
	}
	if task.PayloadJSON != taskIn.PayloadJSON || task.PayloadHash != hash ||
		task.IdempotencyKey != taskIn.IdempotencyKey {
		t.Fatalf("task payload/idempotency = (%q, %q, %q), want (%q, %q, %q)",
			task.PayloadJSON, task.PayloadHash, task.IdempotencyKey,
			taskIn.PayloadJSON, hash, taskIn.IdempotencyKey)
	}
	if task.AttemptCount != 0 || task.MaxAttempts != 5 {
		t.Fatalf("task attempts = (%d, %d), want (0, 5)", task.AttemptCount, task.MaxAttempts)
	}
	if task.NextRunAt != nil {
		t.Fatalf("task NextRunAt = %v, want nil for a new queued task", *task.NextRunAt)
	}
	requireTimestamp(t, "created_at", task.CreatedAt)

	// 确认落为 confirmed，consumed_at 与 now 一致，并回填 task_id。
	status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID)
	if status != ConfirmationStatusConfirmed {
		t.Fatalf("confirmation Status = %q, want %q", status, ConfirmationStatusConfirmed)
	}
	if consumedAt == nil || *consumedAt != now {
		t.Fatalf("confirmation ConsumedAt = %v, want %q", consumedAt, now)
	}
	if taskID == nil || *taskID != task.ID {
		t.Fatalf("confirmation TaskID = %v, want %d", taskID, task.ID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows = %d, want 1", got)
	}

	// 重复消费返回 ErrConfirmationConsumed，不产生第二个任务。
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx, consumeInput(confirmation, now, hash, taskIn)); !errors.Is(err, ErrConfirmationConsumed) {
		t.Fatalf("second ConsumeConfirmationAndCreateTask() error = %v, want ErrConfirmationConsumed", err)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows after duplicate consume = %d, want 1", got)
	}
}

func TestConsumeConfirmationExpired(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "expired-wx")
	site := mustCreateSite(t, st, "https://expired.example", "Expired")

	hash := strings.Repeat("a", 64)
	expiresAt := "2026-11-29T06:00:00.000Z"
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "500001", "idem-expired-1", hash, expiresAt))

	now := "2026-11-29T07:00:00.000Z"
	taskIn := newTaskInput(site.ID, principal.UserID, "expired-task-1", hash)
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx, consumeInput(confirmation, now, hash, taskIn)); !errors.Is(err, ErrConfirmationExpired) {
		t.Fatalf("ConsumeConfirmationAndCreateTask(expired) error = %v, want ErrConfirmationExpired", err)
	}

	// 过期分支必须落库为 expired 且提交，仍未产生任务。
	status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID)
	if status != ConfirmationStatusExpired {
		t.Fatalf("confirmation Status = %q, want %q", status, ConfirmationStatusExpired)
	}
	if consumedAt != nil {
		t.Fatalf("confirmation ConsumedAt = %v, want nil for an expired confirmation", *consumedAt)
	}
	if taskID != nil {
		t.Fatalf("confirmation TaskID = %v, want nil for an expired confirmation", *taskID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 0 {
		t.Fatalf("tasks rows = %d, want 0 for an expired confirmation", got)
	}
	if _, ok, err := st.FindPendingConfirmationByCode(ctx, principal.ID, site.ID, "500001"); err != nil || ok {
		t.Fatalf("FindPendingConfirmationByCode(expired) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestConsumeConfirmationPayloadMismatch(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "mismatch-wx")
	site := mustCreateSite(t, st, "https://mismatch.example", "Mismatch")

	hash := strings.Repeat("a", 64)
	expiresAt := "2030-01-01T00:00:00.000Z"
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "600001", "idem-mismatch-1", hash, expiresAt))

	now := "2026-11-29T07:00:00.000Z"
	taskIn := newTaskInput(site.ID, principal.UserID, "mismatch-task-1", strings.Repeat("b", 64))
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx,
		consumeInput(confirmation, now, strings.Repeat("b", 64), taskIn)); !errors.Is(err, ErrConfirmationMismatch) {
		t.Fatalf("ConsumeConfirmationAndCreateTask(mismatch) error = %v, want ErrConfirmationMismatch", err)
	}

	// 摘要不一致：回滚后确认仍是 pending_confirmation，不产生任务。
	status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID)
	if status != ConfirmationStatusPendingConfirmation {
		t.Fatalf("confirmation Status = %q, want %q after mismatch", status, ConfirmationStatusPendingConfirmation)
	}
	if consumedAt != nil || taskID != nil {
		t.Fatalf("confirmation consumed_at/task_id = (%v, %v), want both nil after mismatch", consumedAt, taskID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 0 {
		t.Fatalf("tasks rows = %d, want 0 after mismatch", got)
	}
}

func TestConsumeConfirmationRollsBackOnTaskConflict(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "conflict-wx")
	site := mustCreateSite(t, st, "https://conflict.example", "Conflict")

	existingHash := strings.Repeat("a", 64)
	existingTask := mustCreateTask(t, st,
		newTaskInput(site.ID, principal.UserID, "shared-idem-key", existingHash))

	newHash := strings.Repeat("b", 64)
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "700001", "shared-idem-key", newHash, "2030-01-01T00:00:00.000Z"))

	now := "2026-11-29T07:00:00.000Z"
	taskIn := newTaskInput(site.ID, principal.UserID, "shared-idem-key", newHash)
	_, err := st.ConsumeConfirmationAndCreateTask(ctx, consumeInput(confirmation, now, newHash, taskIn))
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("ConsumeConfirmationAndCreateTask(conflict) error = %v, want ErrTaskConflict", err)
	}

	// 整个事务回滚：确认仍是 pending_confirmation，未标记消费、未绑定任务。
	status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID)
	if status != ConfirmationStatusPendingConfirmation {
		t.Fatalf("confirmation Status = %q, want %q after rollback", status, ConfirmationStatusPendingConfirmation)
	}
	if consumedAt != nil || taskID != nil {
		t.Fatalf("confirmation consumed_at/task_id = (%v, %v), want both nil after rollback", consumedAt, taskID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows = %d, want 1 (no task created on conflict)", got)
	}
	stored, err := st.GetTask(ctx, existingTask.ID)
	if err != nil {
		t.Fatalf("GetTask(existing) error = %v", err)
	}
	if stored.PayloadHash != existingHash || stored.Status != TaskStatusQueued {
		t.Fatalf("existing task = %+v, want untouched queued task with original hash", stored)
	}
}

func TestCancelConfirmationOnlyPending(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "cancel-conf-wx")
	site := mustCreateSite(t, st, "https://cancel-conf.example", "CancelConf")

	hash := strings.Repeat("a", 64)
	expiresAt := "2030-01-01T00:00:00.000Z"
	confirmation := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "800001", "idem-cancel-1", hash, expiresAt))

	if err := st.CancelConfirmation(ctx, confirmation.ID); err != nil {
		t.Fatalf("CancelConfirmation() error = %v", err)
	}
	status, consumedAt, taskID := mustConfirmationState(t, st, confirmation.ID)
	if status != ConfirmationStatusCancelled {
		t.Fatalf("confirmation Status = %q, want %q", status, ConfirmationStatusCancelled)
	}
	if consumedAt != nil || taskID != nil {
		t.Fatalf("confirmation consumed_at/task_id = (%v, %v), want both nil after cancel", consumedAt, taskID)
	}

	// 已取消不可再次取消：错误必须包含当前状态。
	if err := st.CancelConfirmation(ctx, confirmation.ID); err == nil ||
		!strings.Contains(err.Error(), ConfirmationStatusCancelled) {
		t.Fatalf("CancelConfirmation(cancelled) error = %v, want error containing %q", err, ConfirmationStatusCancelled)
	}

	// 已取消不可再消费。
	now := "2026-11-29T07:00:00.000Z"
	taskIn := newTaskInput(site.ID, principal.UserID, "cancel-conflict-task", hash)
	if _, err := st.ConsumeConfirmationAndCreateTask(ctx,
		consumeInput(confirmation, now, hash, taskIn)); !errors.Is(err, ErrConfirmationConsumed) {
		t.Fatalf("ConsumeConfirmationAndCreateTask(cancelled) error = %v, want ErrConfirmationConsumed", err)
	}

	// 不存在的确认返回包装的 sql.ErrNoRows。
	if err := st.CancelConfirmation(ctx, confirmation.ID+9999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("CancelConfirmation(unknown) error = %v, want errors.Is(err, sql.ErrNoRows)", err)
	}
}

func TestExpireConfirmationsOnlyExpiresOverdue(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	principal := mustCreatePrincipal(t, st, "expire-wx")
	site := mustCreateSite(t, st, "https://expire.example", "Expire")

	hash := strings.Repeat("a", 64)
	overdue := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "900001", "idem-expire-1", hash, "2026-11-29T06:00:00.000Z"))
	future := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "900002", "idem-expire-2", hash, "2030-01-01T00:00:00.000Z"))
	cancelled := mustCreateConfirmation(t, st,
		newConfirmationInput(principal, site, "900003", "idem-expire-3", hash, "2026-11-29T06:00:00.000Z"))
	if err := st.CancelConfirmation(ctx, cancelled.ID); err != nil {
		t.Fatalf("CancelConfirmation() error = %v", err)
	}

	now := "2026-11-29T07:00:00.000Z"
	expired, err := st.ExpireConfirmations(ctx, now)
	if err != nil {
		t.Fatalf("ExpireConfirmations() error = %v", err)
	}
	if expired != 1 {
		t.Fatalf("ExpireConfirmations() = %d, want 1", expired)
	}

	if status, _, _ := mustConfirmationState(t, st, overdue.ID); status != ConfirmationStatusExpired {
		t.Fatalf("overdue confirmation Status = %q, want %q", status, ConfirmationStatusExpired)
	}
	if status, consumedAt, _ := mustConfirmationState(t, st, future.ID); status != ConfirmationStatusPendingConfirmation || consumedAt != nil {
		t.Fatalf("future confirmation = (%q, %v), want still pending and unconsumed", status, consumedAt)
	}
	if status, _, _ := mustConfirmationState(t, st, cancelled.ID); status != ConfirmationStatusCancelled {
		t.Fatalf("cancelled confirmation Status = %q, want %q (must not be overwritten)",
			status, ConfirmationStatusCancelled)
	}

	// 已无到期的 pending 记录：第二次执行返回 0。
	expired, err = st.ExpireConfirmations(ctx, "2026-11-29T09:00:00.000Z")
	if err != nil {
		t.Fatalf("second ExpireConfirmations() error = %v", err)
	}
	if expired != 0 {
		t.Fatalf("second ExpireConfirmations() = %d, want 0", expired)
	}
}
