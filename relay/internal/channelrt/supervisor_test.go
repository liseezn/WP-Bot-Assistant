package channelrt

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
)

type fakeAdapter struct {
	name    string
	started chan struct{}
	stopped chan struct{}
}

func (f *fakeAdapter) Name() string { return f.name }

func (f *fakeAdapter) Send(context.Context, channel.Reply) (channel.Result, error) {
	return channel.Result{}, nil
}

func (f *fakeAdapter) Run(ctx context.Context, _ channel.Handler) error {
	close(f.started)
	<-ctx.Done()
	close(f.stopped)
	return nil
}

type sessionExpiredAdapter struct{ started chan struct{} }

func (f *sessionExpiredAdapter) Name() string { return "expired" }
func (f *sessionExpiredAdapter) Send(context.Context, channel.Reply) (channel.Result, error) {
	return channel.Result{}, nil
}
func (f *sessionExpiredAdapter) Run(ctx context.Context, _ channel.Handler) error {
	close(f.started)
	return channel.ErrSessionExpired
}

func newFakeBridge(t *testing.T, adapter channel.Adapter) *relay.Bridge {
	t.Helper()
	bridge, err := relay.NewBridge(relay.BridgeOptions{
		Processor: &relay.Processor{},
		Adapter:   adapter,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewBridge() error = %v", err)
	}
	return bridge
}

func TestSupervisorStartStop(t *testing.T) {
	first := &fakeAdapter{name: "fake-1", started: make(chan struct{}), stopped: make(chan struct{})}
	supervisor, err := New(context.Background(), func() (*relay.Bridge, error) {
		return newFakeBridge(t, first), nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if supervisor.Running() {
		t.Fatal("must not run before Start")
	}
	if err := supervisor.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	select {
	case <-first.started:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not start")
	}
	if !supervisor.Running() {
		t.Fatal("Running() = false after Start")
	}
	// 幂等：重复 Start 不会创建第二个实例。
	if err := supervisor.Start(context.Background()); err != nil {
		t.Fatalf("second Start() error = %v", err)
	}

	if err := supervisor.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	select {
	case <-first.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not stop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for supervisor.Running() {
		if time.Now().After(deadline) {
			t.Fatal("Running() stayed true after Stop")
		}
		time.Sleep(5 * time.Millisecond)
	}

	second := &fakeAdapter{name: "fake-2", started: make(chan struct{}), stopped: make(chan struct{})}
	supervisor.build = func() (*relay.Bridge, error) { return newFakeBridge(t, second), nil }
	if err := supervisor.Start(context.Background()); err != nil {
		t.Fatalf("restart error = %v", err)
	}
	select {
	case <-second.started:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not restart")
	}
	if err := supervisor.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(second) error = %v", err)
	}
}

func TestSupervisorCredentialExpiredTerminal(t *testing.T) {
	adapter := &sessionExpiredAdapter{started: make(chan struct{})}
	supervisor, err := New(context.Background(), func() (*relay.Bridge, error) {
		return newFakeBridge(t, adapter), nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := supervisor.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	select {
	case <-adapter.started:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not start")
	}
	deadline := time.Now().Add(2 * time.Second)
	for supervisor.Running() {
		if time.Now().After(deadline) {
			t.Fatal("Running() stayed true after session expiry")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !supervisor.CredentialExpired() {
		t.Fatal("CredentialExpired() = false, want true")
	}
	if supervisor.LastError() == "" {
		t.Fatal("LastError() empty")
	}
}

func TestSupervisorBuildError(t *testing.T) {
	supervisor, err := New(context.Background(), func() (*relay.Bridge, error) {
		return nil, errors.New("credential missing")
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := supervisor.Start(context.Background()); err == nil {
		t.Fatal("Start() error = nil, want build error")
	}
	if supervisor.Running() || supervisor.LastError() == "" {
		t.Fatalf("running=%t lastErr=%q", supervisor.Running(), supervisor.LastError())
	}
	if err := supervisor.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() on stopped supervisor error = %v", err)
	}
}
