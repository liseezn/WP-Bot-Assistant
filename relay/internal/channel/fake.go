package channel

import (
	"context"
	"fmt"
	"sync"
)

// Fake 是可编程的适配器替身：可脚本化发送结果，并手动投递入站事件。
// 只用于测试与本地联调，不代表任何真实通道能力。
type Fake struct {
	mu       sync.Mutex
	handler  Handler
	running  bool
	sent     []Reply
	results  []Result
	errs     []error
	counter  int
	runCalls int
}

// NewFake 构造空脚本的 Fake 适配器。
func NewFake() *Fake { return &Fake{} }

// Name 实现 Adapter。
func (f *Fake) Name() string { return "fake" }

// Run 记录 handler 并阻塞到 ctx 取消。
func (f *Fake) Run(ctx context.Context, handler Handler) error {
	f.mu.Lock()
	f.handler = handler
	f.running = true
	f.runCalls++
	f.mu.Unlock()

	<-ctx.Done()

	f.mu.Lock()
	f.running = false
	f.mu.Unlock()
	return nil
}

// Running 报告 Run 是否已进入运行状态。
func (f *Fake) Running() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

// Emit 投递一个事件给已注册的 handler；未运行时返回 false。
func (f *Fake) Emit(envelope Envelope) bool {
	f.mu.Lock()
	handler := f.handler
	f.mu.Unlock()
	if handler == nil {
		return false
	}
	handler(envelope)
	return true
}

// Send 记录回复并按脚本返回结果；脚本耗尽时默认成功。
func (f *Fake) Send(_ context.Context, reply Reply) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.sent = append(f.sent, reply)
	f.counter++

	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return Result{}, err
	}
	if len(f.results) > 0 {
		result := f.results[0]
		f.results = f.results[1:]
		return result, nil
	}
	return Sent(fmt.Sprintf("fake-msg-%d", f.counter)), nil
}

// Script 追加脚本化的发送结果。
func (f *Fake) Script(results ...Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, results...)
}

// ScriptError 追加脚本化的进程内错误。
func (f *Fake) ScriptError(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, errs...)
}

// Sent 返回已发送回复的副本。
func (f *Fake) Sent() []Reply {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Reply, len(f.sent))
	copy(out, f.sent)
	return out
}
