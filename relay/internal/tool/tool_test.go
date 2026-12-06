package tool

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultRegistryContract(t *testing.T) {
	registry := Default()
	all := registry.All()
	if len(all) != 22 {
		t.Fatalf("tools = %d, want 22", len(all))
	}
	wantNames := []string{
		ToolGetSite, ToolGetCapability, ToolListPosts, ToolGetPost, ToolCreateDraft,
		ToolUpdatePost, ToolPublishPost, ToolTrashPost, ToolListComments, ToolGetComment,
		ToolModerateComment,
	}
	seen := make(map[string]bool, len(all))
	for _, def := range all {
		seen[def.Name] = true
		if def.Summary == "" || def.Endpoint == "" {
			t.Fatalf("tool %q missing summary or endpoint", def.Name)
		}
	}
	for _, name := range wantNames {
		if !seen[name] {
			t.Fatalf("tool %q not registered", name)
		}
	}

	publish, ok := registry.Get(ToolPublishPost)
	if !ok || !publish.RequiresConfirmation || publish.Risk != RiskHighWrite || publish.Action != "post.publish" {
		t.Fatalf("publish definition = %+v", publish)
	}
	update, ok := registry.Get(ToolUpdatePost)
	if !ok || !update.Available {
		t.Fatalf("wp_update_post definition = %+v", update)
	}
	if update.RequiresConfirmation {
		t.Fatal("wp_update_post is R1: confirmation depends on target status, not the registry")
	}

	// 提示词列出的正是可调用工具（当前 22 个全部接通）。
	prompt := registry.Prompt()
	for _, name := range wantNames {
		if !strings.Contains(prompt, name) {
			t.Fatalf("prompt missing available tool %q", name)
		}
	}
	if len(registry.Available()) != len(all) {
		t.Fatalf("available tools = %d, want %d", len(registry.Available()), len(all))
	}
}

func TestSchemaJSONMatchesValidationSurface(t *testing.T) {
	registry := Default()
	list, _ := registry.Get(ToolListPosts)

	var document map[string]any
	if err := json.Unmarshal([]byte(list.Schema.JSON()), &document); err != nil {
		t.Fatalf("Schema.JSON() is not valid JSON: %v", err)
	}
	if document["additionalProperties"] != false {
		t.Fatal("schema must set additionalProperties=false")
	}
	properties, ok := document["properties"].(map[string]any)
	if !ok || len(properties) != len(list.Schema.Fields) {
		t.Fatalf("properties = %+v", document["properties"])
	}
	perPage, _ := properties["per_page"].(map[string]any)
	if perPage["type"] != "integer" || perPage["maximum"] != float64(10) {
		t.Fatalf("per_page schema = %+v", perPage)
	}
}

func TestParseArgumentsDefaults(t *testing.T) {
	registry := Default()
	list, _ := registry.Get(ToolListPosts)
	args, err := list.ParseArguments(nil)
	if err != nil {
		t.Fatalf("ParseArguments(nil) error = %v", err)
	}
	if args.String("type") != "post" || args.String("status") != "any" {
		t.Fatalf("defaults = %+v", args)
	}
	if args.Int("page") != 1 || args.Int("per_page") != 5 {
		t.Fatalf("pagination defaults = page %d per_page %d", args.Int("page"), args.Int("per_page"))
	}
	if args.String("orderby") != "date" || args.String("order") != "desc" {
		t.Fatalf("order defaults = %s/%s", args.String("orderby"), args.String("order"))
	}
	if args.Len() != 6 {
		t.Fatalf("args length = %d, want 6 (search has no default)", args.Len())
	}
}

func TestParseArgumentsRejections(t *testing.T) {
	registry := Default()
	list, _ := registry.Get(ToolListPosts)
	getPost, _ := registry.Get(ToolGetPost)
	createDraft, _ := registry.Get(ToolCreateDraft)
	update, _ := registry.Get(ToolUpdatePost)
	moderate, _ := registry.Get(ToolModerateComment)

	tests := []struct {
		name     string
		def      Definition
		raw      string
		wantCode string
	}{
		{name: "unknown field", def: getPost, raw: `{"post_id":1,"force_delete":true}`, wantCode: CodeToolCallInvalid},
		{name: "injected site_id", def: getPost, raw: `{"post_id":1,"site_id":3}`, wantCode: CodeToolCallInvalid},
		{name: "injected confirmed flag", def: getPost, raw: `{"post_id":1,"confirmed":true}`, wantCode: CodeToolCallInvalid},
		{name: "missing required", def: getPost, raw: `{}`, wantCode: CodeToolCallInvalid},
		{name: "wrong type", def: getPost, raw: `{"post_id":"1"}`, wantCode: CodeInputInvalidType},
		{name: "fractional integer", def: getPost, raw: `{"post_id":1.5}`, wantCode: CodeInputInvalidType},
		{name: "string number", def: getPost, raw: `{"post_id":"12"}`, wantCode: CodeInputInvalidType},
		{name: "below minimum", def: getPost, raw: `{"post_id":0}`, wantCode: CodeInputOutOfRange},
		{name: "per_page above tool max", def: list, raw: `{"per_page":50}`, wantCode: CodeInputOutOfRange},
		{name: "unknown enum", def: list, raw: `{"status":"deleted"}`, wantCode: CodeInputOutOfRange},
		{name: "title too long", def: createDraft, raw: `{"title":"` + strings.Repeat("字", 201) + `","content":"x"}`, wantCode: CodeInputTooLong},
		{name: "title empty", def: createDraft, raw: `{"title":"","content":"x"}`, wantCode: CodeInputOutOfRange},
		{name: "control char", def: createDraft, raw: `{"title":"a\u0000b","content":"x"}`, wantCode: CodeInputUnsafeContent},
		{name: "categories too many", def: createDraft, raw: `{"title":"t","content":"x","categories":[` +
			strings.Repeat("1,", 20) + `1]}`, wantCode: CodeInputOutOfRange},
		{name: "categories wrong item", def: createDraft, raw: `{"title":"t","content":"x","categories":["3"]}`,
			wantCode: CodeInputInvalidType},
		{name: "array instead of object", def: getPost, raw: `[]`, wantCode: CodeToolCallInvalid},
		{name: "trailing garbage", def: getPost, raw: `{"post_id":1} {}`, wantCode: CodeToolCallInvalid},
		{name: "update requires a second field", def: update, raw: `{"post_id":1}`, wantCode: CodeToolCallInvalid},
		{name: "moderation action enum", def: moderate, raw: `{"comment_id":1,"action":"delete"}`, wantCode: CodeInputOutOfRange},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := testCase.def.ParseArguments(json.RawMessage(testCase.raw))
			if err == nil {
				t.Fatalf("ParseArguments(%s) error = nil, want %s", testCase.raw, testCase.wantCode)
			}
			if code := ErrCodeOf(err); code != testCase.wantCode {
				t.Fatalf("code = %q, want %q (err %v)", code, testCase.wantCode, err)
			}
		})
	}
}

func TestParseArgumentsAcceptsValidPayload(t *testing.T) {
	registry := Default()
	createDraft, _ := registry.Get(ToolCreateDraft)
	args, err := createDraft.ParseArguments(json.RawMessage(`{
		"title":"  季度更新  ",
		"content":"<p>正文</p>",
		"categories":[3,5],
		"tags":[9],
		"excerpt":"摘要"
	}`))
	if err != nil {
		t.Fatalf("ParseArguments() error = %v", err)
	}
	if args.String("title") != "  季度更新  " {
		t.Fatalf("title = %q, parser must not silently trim", args.String("title"))
	}
	if args.String("content_format") != "html" {
		t.Fatalf("content_format default = %q", args.String("content_format"))
	}
	if got := args.Ints("categories"); len(got) != 2 || got[0] != 3 || got[1] != 5 {
		t.Fatalf("categories = %v", got)
	}
}

func TestCanonicalJSONIsStable(t *testing.T) {
	registry := Default()
	list, _ := registry.Get(ToolListPosts)

	first, err := list.ParseArguments(json.RawMessage(`{"status":"draft","per_page":5}`))
	if err != nil {
		t.Fatalf("ParseArguments() error = %v", err)
	}
	second, err := list.ParseArguments(json.RawMessage(`{ "per_page": 5, "status": "draft" }`))
	if err != nil {
		t.Fatalf("ParseArguments() error = %v", err)
	}
	if first.CanonicalJSON() != second.CanonicalJSON() {
		t.Fatalf("canonical json differs:\n%s\n%s", first.CanonicalJSON(), second.CanonicalJSON())
	}
	want := `{"order":"desc","orderby":"date","page":1,"per_page":5,"status":"draft","type":"post"}`
	if first.CanonicalJSON() != want {
		t.Fatalf("canonical json = %s, want %s", first.CanonicalJSON(), want)
	}
}

func TestParseArgumentsEmptyObjectForms(t *testing.T) {
	registry := Default()
	getSite, _ := registry.Get(ToolGetSite)
	for _, raw := range []string{"", "null", "{}"} {
		args, err := getSite.ParseArguments(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("ParseArguments(%q) error = %v", raw, err)
		}
		if args.Len() != 0 {
			t.Fatalf("args = %+v, want empty", args)
		}
	}
}

func TestParseArgumentsAcceptsJSONString(t *testing.T) {
	def, ok := Default().Get(ToolCreateDraft)
	if !ok {
		t.Fatal("wp_create_draft not registered")
	}
	args, err := def.ParseArguments([]byte(`"{\"title\":\"标题\",\"content\":\"正文\"}"`))
	if err != nil {
		t.Fatalf("ParseArguments string-encoded: %v", err)
	}
	if args.String("title") != "标题" {
		t.Fatalf("title = %q", args.String("title"))
	}
}
