package channel

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func validTextEnvelope() Envelope {
	payload, _ := json.Marshal(map[string]string{"text": "帮助"})
	user, message := "wx_user_1", "msg_1"
	return Envelope{
		EventID:           "evt_1",
		SchemaVersion:     SchemaVersion,
		EventType:         EventMessageText,
		ChannelAccountID:  "default",
		ExternalUserID:    &user,
		ExternalMessageID: &message,
		ReceivedAt:        "2026-11-29T09:00:00.000Z",
		Payload:           payload,
		Source:            "fake@0.0.0",
		DedupKey:          "default:msg_1",
	}
}

func TestParseEnvelopeValid(t *testing.T) {
	envelope := validTextEnvelope()
	encoded, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	parsed, err := ParseEnvelope(encoded)
	if err != nil {
		t.Fatalf("ParseEnvelope() error = %v", err)
	}
	if parsed.EventType != EventMessageText || parsed.ExternalMessageID == nil {
		t.Fatalf("parsed = %+v", parsed)
	}
	if text, err := parsed.Text(); err != nil || text != "帮助" {
		t.Fatalf("Text() = %q, %v", text, err)
	}

	// 未知字段必须被忽略（适配器可以先升级）。
	withExtra := strings.Replace(string(encoded), `"source"`, `"future_field":true,"source"`, 1)
	if _, err := ParseEnvelope([]byte(withExtra)); err != nil {
		t.Fatalf("unknown fields must be ignored: %v", err)
	}
}

func TestParseEnvelopeRejects(t *testing.T) {
	valid := validTextEnvelope()
	encoded, _ := json.Marshal(valid)
	mutate := func(fn func(*Envelope)) string {
		clone := valid
		fn(&clone)
		data, _ := json.Marshal(clone)
		return string(data)
	}
	longPayload := make([]byte, MaxPayloadBytes+1)
	for i := range longPayload {
		longPayload[i] = 'x'
	}

	tests := []struct {
		name string
		data string
	}{
		{name: "empty", data: ""},
		{name: "not json", data: "{not json"},
		{name: "schema major", data: mutate(func(e *Envelope) { e.SchemaVersion = "2.0" })},
		{name: "schema empty", data: mutate(func(e *Envelope) { e.SchemaVersion = "" })},
		{name: "missing event id", data: mutate(func(e *Envelope) { e.EventID = "" })},
		{name: "missing account", data: mutate(func(e *Envelope) { e.ChannelAccountID = "" })},
		{name: "missing source", data: mutate(func(e *Envelope) { e.Source = "" })},
		{name: "missing dedup key", data: mutate(func(e *Envelope) { e.DedupKey = "" })},
		{name: "missing received_at", data: mutate(func(e *Envelope) { e.ReceivedAt = "" })},
		{name: "bad received_at", data: mutate(func(e *Envelope) { e.ReceivedAt = "2026-11-29 09:00:00" })},
		{name: "unknown event type", data: mutate(func(e *Envelope) { e.EventType = "message.video" })},
		{name: "message without user", data: mutate(func(e *Envelope) { e.ExternalUserID = nil })},
		{name: "message without message id", data: mutate(func(e *Envelope) { e.ExternalMessageID = nil })},
		{name: "empty payload", data: mutate(func(e *Envelope) { e.Payload = nil })},
		{name: "null payload", data: mutate(func(e *Envelope) { e.Payload = json.RawMessage("null") })},
		{name: "payload too large", data: mutate(func(e *Envelope) {
			e.Payload = json.RawMessage(`{"blob":"` + string(longPayload) + `"}`)
		})},
		{name: "event too large", data: strings.Repeat("x", MaxEventBytes+1)},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseEnvelope([]byte(testCase.data))
			if err == nil {
				t.Fatal("ParseEnvelope() error = nil")
			}
			channelErr, ok := err.(*Error)
			if !ok || channelErr.Code != CodeMessageInvalid {
				t.Fatalf("error = %v, want CHANNEL_MESSAGE_INVALID", err)
			}
		})
	}

	// 会话事件不要求消息 ID。
	sessionPayload, _ := json.Marshal(map[string]string{"reason": "heartbeat timeout"})
	session := mutate(func(e *Envelope) {
		e.EventType = EventSessionDisconnected
		e.ExternalUserID = nil
		e.ExternalMessageID = nil
		e.Payload = sessionPayload
	})
	if _, err := ParseEnvelope([]byte(session)); err != nil {
		t.Fatalf("session event must be accepted without message ids: %v", err)
	}
	_ = encoded
}

func TestEnvelopeTextErrors(t *testing.T) {
	envelope := validTextEnvelope()
	if _, err := envelope.Text(); err != nil {
		t.Fatalf("Text() error = %v", err)
	}

	session := envelope
	session.EventType = EventSessionConnected
	if _, err := session.Text(); err == nil {
		t.Fatal("non-text event must not yield text")
	}

	invalidJSON := envelope
	invalidJSON.Payload = json.RawMessage("[]")
	if _, err := invalidJSON.Text(); err == nil {
		t.Fatal("array payload must be rejected")
	}

	empty := envelope
	empty.Payload = json.RawMessage(`{"text":"   "}`)
	if _, err := empty.Text(); err == nil {
		t.Fatal("empty text must be rejected")
	}
}

func TestReplyValidate(t *testing.T) {
	valid := Reply{
		RequestID:        "req_1",
		To:               "wx_user_1",
		ReplyToMessageID: "msg_1",
		Format:           FormatText,
		Segments:         []Segment{{Text: "你好"}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	markdown := valid
	markdown.Format = FormatMarkdown
	if err := markdown.Validate(); err == nil {
		t.Fatal("markdown without fallback must be rejected")
	}
	markdown.Fallback = &Segment{Text: "你好"}
	if err := markdown.Validate(); err != nil {
		t.Fatalf("markdown with fallback: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Reply)
	}{
		{name: "missing to", mutate: func(r *Reply) { r.To = "" }},
		{name: "missing reply_to", mutate: func(r *Reply) { r.ReplyToMessageID = "" }},
		{name: "bad format", mutate: func(r *Reply) { r.Format = "html" }},
		{name: "no segments", mutate: func(r *Reply) { r.Segments = nil }},
		{name: "empty segment", mutate: func(r *Reply) { r.Segments = []Segment{{Text: " "}} }},
		{name: "too many segments", mutate: func(r *Reply) {
			r.Segments = make([]Segment, MaxSegments+1)
			for i := range r.Segments {
				r.Segments[i] = Segment{Text: "x"}
			}
		}},
		{name: "segment too long", mutate: func(r *Reply) {
			r.Segments = []Segment{{Text: strings.Repeat("字", MaxSegmentRunes+1)}}
		}},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			reply := valid
			testCase.mutate(&reply)
			if err := reply.Validate(); err == nil {
				t.Fatal("Validate() error = nil")
			}
		})
	}
}

func TestResultHelpers(t *testing.T) {
	sent := Sent("msg_2")
	if sent.Result != OutcomeSent || sent.ChannelMessageID == nil || *sent.ChannelMessageID != "msg_2" {
		t.Fatalf("Sent() = %+v", sent)
	}
	failed := Failed(CodeSendFailed, 2)
	if failed.ErrorCodeOf() != CodeSendFailed || failed.DeliveredSegments != 2 || failed.RetryAfter() != 0 {
		t.Fatalf("Failed() = %+v", failed)
	}
	seconds := 7
	retry := Result{Result: OutcomeFailed, ErrorCode: stringPtr(CodeRateLimited), RetryAfterSeconds: &seconds}
	if retry.RetryAfter() != 7*time.Second {
		t.Fatalf("RetryAfter() = %v", retry.RetryAfter())
	}
	if !RetryableCode(CodeSendFailed) || !RetryableCode(CodeRateLimited) || !RetryableCode(CodeNotConnected) {
		t.Fatal("documented retryable codes must be retryable")
	}
	if RetryableCode(CodeMessageInvalid) || RetryableCode(CodeUnsupportedMessage) || RetryableCode(CodeCredentialExpired) {
		t.Fatal("permanent codes must not be retryable")
	}
}

func stringPtr(value string) *string { return &value }
