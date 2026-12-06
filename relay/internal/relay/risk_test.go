package relay

import "testing"

func TestRiskOf(t *testing.T) {
	cases := []struct {
		action string
		status string
		want   RiskLevel
	}{
		{"post.list", "", RiskL0},
		{"post.create", "", RiskL1},
		{"post.update", "draft", RiskL1},
		{"post.update", "publish", RiskL2},
		{"post.attach_image", "draft", RiskL1},
		{"post.attach_image", "publish", RiskL2},
		{"post.set_seo", "publish", RiskL2},
		{"post.publish", "draft", RiskL2},
		{"post.trash", "publish", RiskL3},
	}
	for _, tc := range cases {
		if got := riskOf(tc.action, tc.status); got != tc.want {
			t.Fatalf("riskOf(%q, %q) = %s, want %s", tc.action, tc.status, got, tc.want)
		}
	}
	if !needsConfirmationFor("post.attach_image", "publish") {
		t.Fatal("published attach must require confirmation")
	}
	if needsConfirmationFor("post.attach_image", "draft") {
		t.Fatal("draft attach must not require confirmation")
	}
}
