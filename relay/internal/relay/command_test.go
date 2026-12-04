package relay

import "testing"

func TestTwoCharCommandParsing(t *testing.T) {
	cases := []struct {
		text  string
		kind  commandKind
		check func(command) bool
	}{
		{"说说 今天不错", cmdShuoshuo, func(c command) bool { return c.content == "今天不错" }},
		{"新建 标题|正文", cmdCreatePost, func(c command) bool { return c.content == "标题|正文" }},
		{"更新 66|新正文", cmdUpdatePost, func(c command) bool { return c.postID == 66 && c.content == "新正文" }},
		{"更新 66", cmdUpdatePost, func(c command) bool { return c.postID == 66 && c.content == "" }},
		{"发布 66", cmdPublish, func(c command) bool { return c.postID == 66 }},
		{"定时 66 2026-12-05 18:00", cmdSchedulePublish, func(c command) bool { return c.postID == 66 && c.scheduleRaw == "2026-12-05 18:00" }},
		{"删除 66", cmdTrash, func(c command) bool { return c.postID == 66 }},
		{"文章", cmdListPosts, func(c command) bool { return c.page == 1 }},
		{"文章 66", cmdPost, func(c command) bool { return c.postID == 66 }},
		{"草稿 2", cmdDrafts, func(c command) bool { return c.page == 2 }},
		{"切换 3", cmdSwitchSite, func(c command) bool { return c.siteID == 3 }},
		{"事件", cmdSiteEvents, func(c command) bool { return true }},
		{"待审", cmdComments, func(c command) bool { return true }},
		{"评论 7", cmdComment, func(c command) bool { return c.commentID == 7 }},
		{"批准 7", cmdApprove, func(c command) bool { return c.commentID == 7 }},
		{"垃圾 7", cmdSpam, func(c command) bool { return c.commentID == 7 }},
		{"删除评论 7", cmdCommentTrash, func(c command) bool { return c.commentID == 7 }},
		{"上传 https://example.com/a.png", cmdUploadMedia, func(c command) bool { return c.mediaURL == "https://example.com/a.png" }},
		{"转写 https://example.com/a.m4a", cmdTranscribe, func(c command) bool { return c.mediaURL == "https://example.com/a.m4a" }},
		{"语音 https://example.com/a.m4a", cmdVoiceDraft, func(c command) bool { return c.mediaURL == "https://example.com/a.m4a" }},
		{"帮助 文章", cmdHelp, func(c command) bool { return c.group == "文章" }},
	}
	for _, tc := range cases {
		got := parseCommand(tc.text)
		if got.kind != tc.kind || !tc.check(got) {
			t.Fatalf("parseCommand(%q) = %+v, want kind=%v", tc.text, got, tc.kind)
		}
	}
}

func TestHelpGroupText(t *testing.T) {
	if text := helpGroup("文章"); text == "" || !containsAll(text, "新建", "发布") {
		t.Fatalf("helpGroup(文章) = %q", text)
	}
	if text := helpGroup("不存在"); !containsAll(text, "可用分组") {
		t.Fatalf("unknown group = %q", text)
	}
}

func containsAll(text string, parts ...string) bool {
	for _, part := range parts {
		if !contains(text, part) {
			return false
		}
	}
	return true
}

func contains(text, sub string) bool {
	for i := 0; i+len(sub) <= len(text); i++ {
		if text[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
