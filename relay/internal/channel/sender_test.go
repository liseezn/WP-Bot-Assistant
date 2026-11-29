package channel

import (
	"context"
	"errors"
	"testing"
	"time"
)

// testReply 返回一条通过校验的回复。
func testReply() Reply {
	return Reply{
		RequestID:        "req_test",
		To:               "wx_user_1",
		ReplyToMessageID: "msg_1",
		Format:           FormatText,
		Segments:         []Segment{{Text: "收到"}},
	}
}

// newTestSender 返回注入无等待 sleep 与固定随机源的发送器。
func newTestSender(t *testing.T, adapter Adapter, opts SenderOptions) (*Sender, *[]time.Duration) {
	t.Helper()
	var waits []time.Duration
	opts.Adapter = adapter
	opts.Sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	opts.Rand = func() float64 { return 0.5 }
	return NewSender(opts), &waits
}

func TestSenderSentFirstAttempt(t *testing.T) {
	fake := NewFake()
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil || result.Result != OutcomeSent {
		t.Fatalf("Send() = %+v, %v", result, err)
	}
	if len(*waits) != 0 {
		t.Fatalf("no wait expected, got %v", *waits)
	}
	if len(fake.Sent()) != 1 {
		t.Fatalf("sent = %d, want 1", len(fake.Sent()))
	}
}

func TestSenderRetriesRetryable(t *testing.T) {
	fake := NewFake()
	fake.Script(Failed(CodeSendFailed, 0), Failed(CodeNotConnected, 0))
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil || result.Result != OutcomeSent {
		t.Fatalf("Send() = %+v, %v", result, err)
	}
	if len(*waits) != 2 {
		t.Fatalf("waits = %v, want 2", *waits)
	}
	// 固定随机源 0.5 时抖动为 0：1s、2s。
	if (*waits)[0] != time.Second || (*waits)[1] != 2*time.Second {
		t.Fatalf("backoff = %v", *waits)
	}
}

func TestSenderHonoursRetryAfter(t *testing.T) {
	fake := NewFake()
	seconds := 9
	rateLimited := Result{Result: OutcomeFailed, ErrorCode: stringPtr(CodeRateLimited), RetryAfterSeconds: &seconds}
	fake.Script(rateLimited)
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil || result.Result != OutcomeSent {
		t.Fatalf("Send() = %+v, %v", result, err)
	}
	if len(*waits) != 1 || (*waits)[0] != 9*time.Second {
		t.Fatalf("waits = %v, want single 9s wait", *waits)
	}
}

func TestSenderPermanentFailureNoRetry(t *testing.T) {
	fake := NewFake()
	fake.Script(Failed(CodeUnsupportedMessage, 0), Failed(CodeCredentialExpired, 0))
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeUnsupportedMessage {
		t.Fatalf("result = %+v", result)
	}
	if len(*waits) != 0 {
		t.Fatalf("permanent failure must not wait, got %v", *waits)
	}
	if len(fake.Sent()) != 1 {
		t.Fatalf("sent = %d, want 1 (no retry)", len(fake.Sent()))
	}
}

func TestSenderUnknownNoRetry(t *testing.T) {
	fake := NewFake()
	fake.Script(Result{Result: OutcomeUnknown, ErrorCode: stringPtr(CodeSendFailed)})
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeUnknown {
		t.Fatalf("result = %+v", result)
	}
	if len(*waits) != 0 || len(fake.Sent()) != 1 {
		t.Fatalf("unknown must not retry: waits=%v sent=%d", *waits, len(fake.Sent()))
	}
}

func TestSenderExhaustsAttempts(t *testing.T) {
	fake := NewFake()
	fake.Script(Failed(CodeSendFailed, 0), Failed(CodeSendFailed, 0), Failed(CodeSendFailed, 0))
	sender, waits := newTestSender(t, fake, SenderOptions{MaxAttempts: 3})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeSendFailed {
		t.Fatalf("result = %+v", result)
	}
	if len(fake.Sent()) != 3 || len(*waits) != 2 {
		t.Fatalf("sent=%d waits=%d, want 3 and 2", len(fake.Sent()), len(*waits))
	}
}

func TestSenderInvalidReplyNoRetry(t *testing.T) {
	fake := NewFake()
	sender, waits := newTestSender(t, fake, SenderOptions{})
	reply := testReply()
	reply.Segments = nil

	result, err := sender.Send(context.Background(), reply)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeMessageInvalid {
		t.Fatalf("result = %+v", result)
	}
	if len(*waits) != 0 || len(fake.Sent()) != 0 {
		t.Fatalf("invalid reply must not be sent: waits=%v sent=%d", *waits, len(fake.Sent()))
	}
}

func TestSenderRetryWaitTooLongFails(t *testing.T) {
	fake := NewFake()
	seconds := 400
	fake.Script(Result{Result: OutcomeFailed, ErrorCode: stringPtr(CodeRateLimited), RetryAfterSeconds: &seconds})
	sender, _ := newTestSender(t, fake, SenderOptions{MaxWait: 300 * time.Second})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeRateLimited {
		t.Fatalf("result = %+v", result)
	}
	if len(fake.Sent()) != 1 {
		t.Fatalf("must fail immediately when Retry-After exceeds the limit, sent=%d", len(fake.Sent()))
	}
}

func TestSenderAdapterErrorIsRetryable(t *testing.T) {
	fake := NewFake()
	fake.ScriptError(errors.New("boom"))
	sender, waits := newTestSender(t, fake, SenderOptions{})
	result, err := sender.Send(context.Background(), testReply())
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeSent || len(*waits) != 1 {
		t.Fatalf("result=%+v waits=%v", result, *waits)
	}
}

func TestSenderContextCancelDuringWait(t *testing.T) {
	fake := NewFake()
	fake.Script(Failed(CodeSendFailed, 0))
	ctx, cancel := context.WithCancel(context.Background())
	opts := SenderOptions{
		Adapter: fake,
		Sleep: func(context.Context, time.Duration) error {
			cancel()
			return ctx.Err()
		},
	}
	sender := NewSender(opts)
	if _, err := sender.Send(ctx, testReply()); err == nil {
		t.Fatal("Send() error = nil, want context cancellation")
	}
}

func TestSenderNilAdapter(t *testing.T) {
	sender := NewSender(SenderOptions{})
	if _, err := sender.Send(context.Background(), testReply()); !errors.Is(err, ErrClosed) {
		t.Fatalf("error = %v, want ErrClosed", err)
	}
}
