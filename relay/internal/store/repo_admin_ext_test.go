package store

import (
	"context"
	"errors"
	"testing"
)

func TestListUsersAndPrincipals(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "管理员")
	account, _ := st.EnsureChannelAccount(ctx, "ilink", "default")
	if _, err := st.BindPrincipal(ctx, account.ID, "wx_admin", user.ID); err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}

	users, err := st.ListUsers(ctx, 50)
	if err != nil || len(users) < 1 {
		t.Fatalf("ListUsers() = %v, %v", users, err)
	}
	principals, err := st.ListPrincipals(ctx, 50)
	if err != nil || len(principals) != 1 || principals[0].ExternalUserID != "wx_admin" {
		t.Fatalf("ListPrincipals() = %+v, %v", principals, err)
	}
	if principals[0].DisplayName != "管理员" {
		t.Fatalf("display name = %q", principals[0].DisplayName)
	}

	if err := st.RevokePrincipalByID(ctx, principals[0].ID); err != nil {
		t.Fatalf("RevokePrincipalByID() error = %v", err)
	}
	principals, _ = st.ListPrincipals(ctx, 50)
	if principals[0].Status != PrincipalStatusRevoked {
		t.Fatalf("principal status = %q", principals[0].Status)
	}
	if err := st.RevokePrincipalByID(ctx, principals[0].ID); !errors.Is(err, ErrPrincipalNotFound) {
		t.Fatalf("revoke again = %v", err)
	}
}

func TestRetryTask(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "管理员")
	site, _ := st.CreateSite(ctx, CreateSiteInput{URL: "https://example.com", Name: "站点", CredentialRef: "v1:x", Status: SiteStatusActive})

	task, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: site.ID, UserID: user.ID, Action: "post.publish",
		PayloadJSON: "{}", PayloadHash: "h", IdempotencyKey: "k",
	})
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	// queued 不可重试（非失败/取消/待对账）。
	if err := st.RetryTask(ctx, task.ID); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("retry queued = %v", err)
	}
	// 置为失败后可重试。
	if _, err := st.DB().ExecContext(ctx, `UPDATE tasks SET status='failed' WHERE id=?`, task.ID); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if err := st.RetryTask(ctx, task.ID); err != nil {
		t.Fatalf("RetryTask() error = %v", err)
	}
	got, _ := st.GetTask(ctx, task.ID)
	if got.Status != TaskStatusQueued || got.AttemptCount != 0 {
		t.Fatalf("task = %+v", got)
	}
	if err := st.RetryTask(ctx, task.ID+9999); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("retry missing = %v", err)
	}
}

func TestUserAutoConfirmRoundtrip(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "自动确认用户")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	enabled, err := st.GetUserAutoConfirm(ctx, user.ID)
	if err != nil || enabled {
		t.Fatalf("default auto_confirm = %t err=%v", enabled, err)
	}
	if err := st.SetUserAutoConfirm(ctx, user.ID, true); err != nil {
		t.Fatalf("SetUserAutoConfirm: %v", err)
	}
	enabled, err = st.GetUserAutoConfirm(ctx, user.ID)
	if err != nil || !enabled {
		t.Fatalf("after set auto_confirm = %t err=%v", enabled, err)
	}
}

func TestMembershipsForSite(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "成员用户")
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://blog.example.com", Name: "博客", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if err := st.UpsertMembership(ctx, site.ID, user.ID, RoleOwner); err != nil {
		t.Fatalf("UpsertMembership: %v", err)
	}
	memberships, err := st.ListMembershipsForSite(ctx, site.ID)
	if err != nil || len(memberships) != 1 || memberships[0].UserID != user.ID || memberships[0].Role != RoleOwner {
		t.Fatalf("memberships = %+v err=%v", memberships, err)
	}
}

func TestDeleteSiteForce(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "删站用户")
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://dead.example.com", Name: "坏站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if err := st.UpsertMembership(ctx, site.ID, user.ID, RoleOwner); err != nil {
		t.Fatalf("UpsertMembership: %v", err)
	}
	if _, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: site.ID, UserID: user.ID, Action: "post.publish",
		PayloadJSON: `{}`, PayloadHash: "hash", IdempotencyKey: "idem-force-1", MaxAttempts: 3,
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := st.DeleteSite(ctx, site.ID); !errors.Is(err, ErrSiteInUse) {
		t.Fatalf("DeleteSite = %v, want ErrSiteInUse", err)
	}
	if err := st.DeleteSiteForce(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSiteForce: %v", err)
	}
	if _, err := st.GetSite(ctx, site.ID); !errors.Is(err, ErrSiteNotFound) {
		t.Fatalf("GetSite after force delete = %v", err)
	}
}

func TestUserContentPreferences(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "偏好用户")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	prefs, err := st.GetUserPreferences(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUserPreferences defaults: %v", err)
	}
	if prefs.DefaultPostStatus != "draft" || prefs.DefaultLanguage != "zh-CN" {
		t.Fatalf("defaults = %+v", prefs)
	}
	if err := st.SetUserContentPreferences(ctx, user.ID, "pending", "en-US", "简洁"); err != nil {
		t.Fatalf("SetUserContentPreferences: %v", err)
	}
	updated, err := st.GetUserPreferences(ctx, user.ID)
	if err != nil || updated.DefaultPostStatus != "pending" || updated.DefaultLanguage != "en-US" || updated.WritingStyle != "简洁" {
		t.Fatalf("updated = %+v err=%v", updated, err)
	}
}
