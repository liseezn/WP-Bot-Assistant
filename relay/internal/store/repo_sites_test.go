package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCreateGetAndListSitesForUser(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	owner := mustCreateUser(t, st, "Owner")
	otherOwner := mustCreateUser(t, st, "OtherOwner")
	newcomer := mustCreateUser(t, st, "Newcomer")

	// Status 为空时默认 pending；CredentialRef 允许为空（Phase 2 先登记站点）。
	siteA, err := st.CreateSite(ctx, CreateSiteInput{URL: "https://a.example", Name: "A"})
	if err != nil {
		t.Fatalf("CreateSite(A) error = %v", err)
	}
	if siteA.Status != SiteStatusPending {
		t.Fatalf("siteA Status = %q, want %q", siteA.Status, SiteStatusPending)
	}
	if siteA.CredentialRef != "" {
		t.Fatalf("siteA CredentialRef = %q, want empty", siteA.CredentialRef)
	}
	if siteA.Timezone != "UTC" {
		t.Fatalf("siteA Timezone = %q, want UTC default", siteA.Timezone)
	}
	if siteA.WPVersion != "" || siteA.PluginVersion != "" || siteA.APIVersion != "" {
		t.Fatalf("siteA versions = (%q, %q, %q), want empty before first check",
			siteA.WPVersion, siteA.PluginVersion, siteA.APIVersion)
	}
	if siteA.LastCheckedAt != nil || siteA.LastErrorCode != nil {
		t.Fatalf("siteA health snapshot = (%v, %v), want nil before first check",
			siteA.LastCheckedAt, siteA.LastErrorCode)
	}
	requireTimestamp(t, "created_at", siteA.CreatedAt)
	requireTimestamp(t, "updated_at", siteA.UpdatedAt)

	gotA, err := st.GetSite(ctx, siteA.ID)
	if err != nil {
		t.Fatalf("GetSite() error = %v", err)
	}
	if gotA.ID != siteA.ID || gotA.URL != "https://a.example" || gotA.Name != "A" ||
		gotA.Status != SiteStatusPending || gotA.Timezone != "UTC" || gotA.CredentialRef != "" {
		t.Fatalf("GetSite() = %+v, want the created siteA", gotA)
	}

	siteB, err := st.CreateSite(ctx, CreateSiteInput{
		URL:           "https://b.example",
		Name:          "B",
		CredentialRef: "wp-app-password-ref",
		Status:        SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite(B) error = %v", err)
	}
	if siteB.Status != SiteStatusActive || siteB.CredentialRef != "wp-app-password-ref" {
		t.Fatalf("siteB = %+v, want active with credential ref", siteB)
	}

	siteC, err := st.CreateSite(ctx, CreateSiteInput{URL: "https://c.example", Name: "C", Status: SiteStatusActive})
	if err != nil {
		t.Fatalf("CreateSite(C) error = %v", err)
	}

	// owner 关联 A、C；otherOwner 只关联 B；newcomer 没有任何成员关系。
	for _, membership := range []struct {
		siteID int64
		userID int64
		role   string
	}{
		{siteA.ID, owner.ID, RoleOwner},
		{siteC.ID, owner.ID, RoleEditor},
		{siteB.ID, otherOwner.ID, RoleAdmin},
	} {
		if err := st.UpsertMembership(ctx, membership.siteID, membership.userID, membership.role); err != nil {
			t.Fatalf("UpsertMembership(site=%d, user=%d) error = %v", membership.siteID, membership.userID, err)
		}
	}

	sites, err := st.ListSitesForUser(ctx, owner.ID)
	if err != nil {
		t.Fatalf("ListSitesForUser(owner) error = %v", err)
	}
	if len(sites) != 2 {
		t.Fatalf("ListSitesForUser(owner) len = %d, want 2", len(sites))
	}
	if sites[0].ID != siteA.ID || sites[1].ID != siteC.ID {
		t.Fatalf("ListSitesForUser(owner) ids = [%d, %d], want [%d, %d] in ascending order",
			sites[0].ID, sites[1].ID, siteA.ID, siteC.ID)
	}

	otherSites, err := st.ListSitesForUser(ctx, otherOwner.ID)
	if err != nil {
		t.Fatalf("ListSitesForUser(otherOwner) error = %v", err)
	}
	if len(otherSites) != 1 || otherSites[0].ID != siteB.ID {
		t.Fatalf("ListSitesForUser(otherOwner) = %+v, want only siteB", otherSites)
	}

	empty, err := st.ListSitesForUser(ctx, newcomer.ID)
	if err != nil {
		t.Fatalf("ListSitesForUser(newcomer) error = %v", err)
	}
	if empty == nil {
		t.Fatal("ListSitesForUser(newcomer) = nil, want non-nil empty slice")
	}
	if len(empty) != 0 {
		t.Fatalf("ListSitesForUser(newcomer) len = %d, want 0", len(empty))
	}

	// disabled 站点不参与业务：停用 A 后 owner 只剩 C。
	if err := st.MarkSiteChecked(ctx, MarkSiteCheckedInput{ID: siteA.ID, Status: SiteStatusDisabled}); err != nil {
		t.Fatalf("MarkSiteChecked(disable A) error = %v", err)
	}
	sites, err = st.ListSitesForUser(ctx, owner.ID)
	if err != nil {
		t.Fatalf("ListSitesForUser(owner) after disable error = %v", err)
	}
	if len(sites) != 1 || sites[0].ID != siteC.ID {
		t.Fatalf("ListSitesForUser(owner) after disable = %+v, want only siteC", sites)
	}

	if _, err := st.GetSite(ctx, siteC.ID+9999); !errors.Is(err, ErrSiteNotFound) {
		t.Fatalf("GetSite(unknown) error = %v, want errors.Is(err, ErrSiteNotFound)", err)
	}
}

func TestUpsertMembershipUpdatesRoleWithoutDuplicateRows(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "Member")
	site := mustCreateSite(t, st, "https://member.example", "Member")

	if err := st.UpsertMembership(ctx, site.ID, user.ID, RoleEditor); err != nil {
		t.Fatalf("first UpsertMembership() error = %v", err)
	}
	if err := st.UpsertMembership(ctx, site.ID, user.ID, RoleAdmin); err != nil {
		t.Fatalf("second UpsertMembership() error = %v", err)
	}

	memberships, err := st.ListMembershipsForUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListMembershipsForUser() error = %v", err)
	}
	if len(memberships) != 1 {
		t.Fatalf("memberships len = %d, want 1 (role change must update in place)", len(memberships))
	}
	membership := memberships[0]
	if membership.SiteID != site.ID || membership.UserID != user.ID {
		t.Fatalf("membership = %+v, want site %d user %d", membership, site.ID, user.ID)
	}
	if membership.Role != RoleAdmin {
		t.Fatalf("Role = %q, want %q", membership.Role, RoleAdmin)
	}
	if membership.CapabilitiesJSON != "{}" {
		t.Fatalf("CapabilitiesJSON = %q, want default {}", membership.CapabilitiesJSON)
	}
	requireTimestamp(t, "created_at", membership.CreatedAt)
	requireTimestamp(t, "updated_at", membership.UpdatedAt)

	if got := countRows(t, st,
		`SELECT COUNT(*) FROM site_memberships WHERE site_id = ? AND user_id = ?`,
		site.ID, user.ID); got != 1 {
		t.Fatalf("site_memberships rows = %d, want 1", got)
	}

	// 角色取值受数据库 CHECK 约束：非法角色必须报错且不落库。
	if err := st.UpsertMembership(ctx, site.ID, user.ID, "superuser"); err == nil {
		t.Fatal("UpsertMembership(invalid role) error = nil, want error")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM site_memberships`); got != 1 {
		t.Fatalf("site_memberships rows after invalid role = %d, want 1", got)
	}

	empty, err := st.ListMembershipsForUser(ctx, user.ID+9999)
	if err != nil {
		t.Fatalf("ListMembershipsForUser(unknown) error = %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("ListMembershipsForUser(unknown) = %#v, want non-nil empty slice", empty)
	}
}

func TestMarkSiteCheckedUpdatesHealthFields(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	site := mustCreateSite(t, st, "https://health.example", "Health")

	checkedAt := nowTimestamp()
	startedAt := requireTimestamp(t, "started_at", checkedAt)
	if err := st.MarkSiteChecked(ctx, MarkSiteCheckedInput{
		ID:            site.ID,
		Status:        SiteStatusActive,
		WPVersion:     "6.8.2",
		PluginVersion: "1.3.0",
		APIVersion:    "v1",
		Timezone:      "Asia/Shanghai",
		ErrorCode:     "WP_HEALTH_TIMEOUT",
	}); err != nil {
		t.Fatalf("MarkSiteChecked() error = %v", err)
	}

	got, err := st.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite() error = %v", err)
	}
	if got.Status != SiteStatusActive {
		t.Fatalf("Status = %q, want %q", got.Status, SiteStatusActive)
	}
	if got.WPVersion != "6.8.2" || got.PluginVersion != "1.3.0" || got.APIVersion != "v1" {
		t.Fatalf("versions = (%q, %q, %q), want (6.8.2, 1.3.0, v1)",
			got.WPVersion, got.PluginVersion, got.APIVersion)
	}
	if got.Timezone != "Asia/Shanghai" {
		t.Fatalf("Timezone = %q, want Asia/Shanghai", got.Timezone)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "WP_HEALTH_TIMEOUT" {
		t.Fatalf("LastErrorCode = %v, want WP_HEALTH_TIMEOUT", got.LastErrorCode)
	}
	if got.LastCheckedAt == nil {
		t.Fatal("LastCheckedAt = nil, want check timestamp")
	}
	firstChecked := requireTimestamp(t, "last_checked_at", *got.LastCheckedAt)
	if firstChecked.Before(startedAt) {
		t.Fatalf("last_checked_at = %q, want not before check start %q", *got.LastCheckedAt, checkedAt)
	}
	requireTimestamp(t, "updated_at", got.UpdatedAt)

	// 第二次检查成功：版本刷新、空错误码清空上一次错误、时区可更新。
	time.Sleep(5 * time.Millisecond)
	if err := st.MarkSiteChecked(ctx, MarkSiteCheckedInput{
		ID:            site.ID,
		Status:        SiteStatusActive,
		WPVersion:     "6.8.3",
		PluginVersion: "1.3.1",
		APIVersion:    "v1",
		Timezone:      "Asia/Tokyo",
	}); err != nil {
		t.Fatalf("second MarkSiteChecked() error = %v", err)
	}

	got, err = st.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite() after second check error = %v", err)
	}
	if got.WPVersion != "6.8.3" || got.PluginVersion != "1.3.1" {
		t.Fatalf("versions = (%q, %q), want (6.8.3, 1.3.1)", got.WPVersion, got.PluginVersion)
	}
	if got.Timezone != "Asia/Tokyo" {
		t.Fatalf("Timezone = %q, want Asia/Tokyo", got.Timezone)
	}
	if got.LastErrorCode != nil {
		t.Fatalf("LastErrorCode = %v, want nil after successful check", *got.LastErrorCode)
	}
	if got.LastCheckedAt == nil {
		t.Fatal("last_checked_at = nil after second check")
	}
	if !requireTimestamp(t, "last_checked_at", *got.LastCheckedAt).After(firstChecked) {
		t.Fatalf("last_checked_at = %q, want refreshed after %q", *got.LastCheckedAt, firstChecked.Format(timestampLayout))
	}

	// 不存在的站点必须报错，避免调用方把「没更新到」当成成功。
	if err := st.MarkSiteChecked(ctx, MarkSiteCheckedInput{ID: site.ID + 9999, Status: SiteStatusActive}); err == nil {
		t.Fatal("MarkSiteChecked(unknown site) error = nil, want error")
	}
}

// mustCreateSite 创建测试站点，失败即终止当前测试。
func mustCreateSite(t *testing.T, st *Store, url, name string) Site {
	t.Helper()
	site, err := st.CreateSite(context.Background(), CreateSiteInput{
		URL:    url,
		Name:   name,
		Status: SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite(%q) error = %v", url, err)
	}
	return site
}

func TestSiteMetaUpdateAndDelete(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "管理员")
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://example.com", Name: "旧名", CredentialRef: "v1:x", Status: SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	if err := st.UpdateSiteMeta(ctx, site.ID, "新名", "我的主站"); err != nil {
		t.Fatalf("UpdateSiteMeta() error = %v", err)
	}
	got, err := st.GetSite(ctx, site.ID)
	if err != nil || got.Name != "新名" || got.Note != "我的主站" {
		t.Fatalf("site = %+v, %v", got, err)
	}
	if err := st.UpdateSiteMeta(ctx, site.ID+9999, "x", ""); !errors.Is(err, ErrSiteNotFound) {
		t.Fatalf("UpdateSiteMeta(unknown) error = %v", err)
	}

	// 有任务时不能删。
	busy, _ := st.CreateSite(ctx, CreateSiteInput{URL: "https://b.example.com", Name: "B", CredentialRef: "v1:x", Status: SiteStatusActive})
	if _, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: busy.ID, UserID: user.ID, Action: "post.publish",
		PayloadJSON: "{}", PayloadHash: "h", IdempotencyKey: "k",
	}); err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if err := st.DeleteSite(ctx, busy.ID); !errors.Is(err, ErrSiteInUse) {
		t.Fatalf("DeleteSite(busy) error = %v, want ErrSiteInUse", err)
	}

	// 无任务可删。
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite() error = %v", err)
	}
	if err := st.DeleteSite(ctx, site.ID); !errors.Is(err, ErrSiteNotFound) {
		t.Fatalf("DeleteSite(again) error = %v", err)
	}
}
