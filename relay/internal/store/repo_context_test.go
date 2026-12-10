package store

import (
	"context"
	"testing"
)

// contextFixture 准备两个用户、两个站点与会话。
func contextFixture(t *testing.T) (*Store, ConversationSession, ConversationSession) {
	t.Helper()
	st := openMigratedStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "上下文用户")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	siteA, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://a.example.com", Name: "站点A", RouteSecret: "abcdefghij", CredentialRef: "cred-a",
	})
	if err != nil {
		t.Fatalf("CreateSite A: %v", err)
	}
	siteB, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://b.example.com", Name: "站点B", RouteSecret: "abcdefghij", CredentialRef: "cred-b",
	})
	if err != nil {
		t.Fatalf("CreateSite B: %v", err)
	}
	account, err := st.EnsureChannelAccount(ctx, "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount: %v", err)
	}
	principal, err := st.BindPrincipal(ctx, account.ID, "wx-context", user.ID)
	if err != nil {
		t.Fatalf("BindPrincipal: %v", err)
	}
	sessionA, err := st.EnsureConversationSession(ctx, principal.ID, siteA.ID)
	if err != nil {
		t.Fatalf("EnsureConversationSession A: %v", err)
	}
	sessionB, err := st.EnsureConversationSession(ctx, principal.ID, siteB.ID)
	if err != nil {
		t.Fatalf("EnsureConversationSession B: %v", err)
	}
	if sessionA.ID == sessionB.ID {
		t.Fatalf("sessions must differ per site: %d", sessionA.ID)
	}
	return st, sessionA, sessionB
}

func TestConversationSessionsAreIsolatedPerSite(t *testing.T) {
	st, sessionA, sessionB := contextFixture(t)
	ctx := context.Background()

	if err := st.SetConversationState(ctx, ConversationState{
		SessionID: sessionA.ID, CurrentPostID: 42, CurrentPostType: "post",
	}); err != nil {
		t.Fatalf("SetConversationState A: %v", err)
	}
	stateA, err := st.GetConversationState(ctx, sessionA.ID)
	if err != nil || stateA.CurrentPostID != 42 {
		t.Fatalf("state A = %+v err=%v", stateA, err)
	}
	stateB, err := st.GetConversationState(ctx, sessionB.ID)
	if err != nil || stateB.CurrentPostID != 0 {
		t.Fatalf("state B = %+v err=%v (must not inherit A)", stateB, err)
	}
}

func TestConversationMessagesTrimAndClear(t *testing.T) {
	st, session, _ := contextFixture(t)
	ctx := context.Background()
	for i := 0; i < 6; i++ {
		if err := st.AppendConversationMessage(ctx, session.ID, "user", "问题", "req", 2); err != nil {
			t.Fatalf("Append user: %v", err)
		}
		if err := st.AppendConversationMessage(ctx, session.ID, "assistant", "回答", "req", 2); err != nil {
			t.Fatalf("Append assistant: %v", err)
		}
	}
	history, err := st.ConversationHistory(ctx, session.ID, 2)
	if err != nil {
		t.Fatalf("ConversationHistory: %v", err)
	}
	if len(history) != 4 {
		t.Fatalf("history len = %d, want 4 (2 turns)", len(history))
	}
	if history[len(history)-1].Role != "assistant" {
		t.Fatalf("last role = %q", history[len(history)-1].Role)
	}
	if err := st.ClearConversation(ctx, session.ID); err != nil {
		t.Fatalf("ClearConversation: %v", err)
	}
	history, _ = st.ConversationHistory(ctx, session.ID, 0)
	if len(history) != 0 {
		t.Fatalf("history after clear = %d", len(history))
	}
}

func TestPurgeExpiredConversations(t *testing.T) {
	st, session, _ := contextFixture(t)
	ctx := context.Background()
	if err := st.AppendConversationMessage(ctx, session.ID, "user", "旧消息", "req", 0); err != nil {
		t.Fatalf("Append: %v", err)
	}
	removed, err := st.PurgeExpiredConversations(ctx, "2999-01-01T00:00:00Z")
	if err != nil {
		t.Fatalf("PurgeExpiredConversations: %v", err)
	}
	if removed == 0 {
		t.Fatalf("purged = 0, want >0")
	}
	history, _ := st.ConversationHistory(ctx, session.ID, 0)
	if len(history) != 0 {
		t.Fatalf("history after purge = %d", len(history))
	}
}

func TestMessageTextCache(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	account, err := st.EnsureChannelAccount(ctx, "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount: %v", err)
	}
	if err := st.SaveMessageText(ctx, MessageTextInput{
		ChannelAccountID: account.ID, Direction: MessageTextIn,
		ExternalUserID: "u1", ExternalMessageID: "7536746101469442568", Text: "被引用的入站原文",
	}); err != nil {
		t.Fatalf("SaveMessageText in: %v", err)
	}
	if text, err := st.FindInboundText(ctx, account.ID, "7536746101469442568"); err != nil || text != "被引用的入站原文" {
		t.Fatalf("FindInboundText = %q err=%v", text, err)
	}
	if err := st.SaveMessageText(ctx, MessageTextInput{
		ChannelAccountID: account.ID, Direction: MessageTextOut,
		ExternalUserID: "u1", Text: "机器人回复一",
	}); err != nil {
		t.Fatalf("SaveMessageText out: %v", err)
	}
	if err := st.SaveMessageText(ctx, MessageTextInput{
		ChannelAccountID: account.ID, Direction: MessageTextOut,
		ExternalUserID: "u1", Text: "机器人回复二",
	}); err != nil {
		t.Fatalf("SaveMessageText out 2: %v", err)
	}
	since := "2000-01-01T00:00:00.000Z"
	if text, err := st.LastOutboundText(ctx, account.ID, "u1", since); err != nil || text != "机器人回复二" {
		t.Fatalf("LastOutboundText = %q err=%v", text, err)
	}
	// 未来时间窗查不到。
	if text, _ := st.LastOutboundText(ctx, account.ID, "u1", "2999-01-01T00:00:00.000Z"); text != "" {
		t.Fatalf("future window = %q", text)
	}
}
