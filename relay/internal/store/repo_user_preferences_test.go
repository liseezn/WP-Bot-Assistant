package store

import (
	"context"
	"testing"
)

func TestUserPreferencesDefaultSite(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "管理员")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if _, ok, err := st.GetDefaultSiteID(ctx, user.ID); err != nil || ok {
		t.Fatalf("GetDefaultSiteID() = %t, %v", ok, err)
	}
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://example.com", Name: "站点", CredentialRef: "v1:x", Status: SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	if err := st.SetDefaultSite(ctx, user.ID, site.ID); err != nil {
		t.Fatalf("SetDefaultSite() error = %v", err)
	}
	if id, ok, err := st.GetDefaultSiteID(ctx, user.ID); err != nil || !ok || id != site.ID {
		t.Fatalf("GetDefaultSiteID() = %d/%t, %v", id, ok, err)
	}
	// UPSERT：重复设置不产生新行。
	if err := st.SetDefaultSite(ctx, user.ID, site.ID); err != nil {
		t.Fatalf("SetDefaultSite(again) error = %v", err)
	}
	var count int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM user_preferences WHERE user_id = ?`, user.ID).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d", count)
	}
}
