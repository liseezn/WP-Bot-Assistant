package channel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

// Stdio 是本地联调通道：从 reader 逐行读取 JSON 事件，把回复以 JSON 行写回 writer。
//
// 它不模拟任何真实通道能力，只用于在没有 iLink 的情况下端到端联调
// （docs/development.md 本地联调一节）。生产环境不得启用。
type Stdio struct {
	reader io.Reader
	writer io.Writer
	mu     sync.Mutex
	sent   int
}

// NewStdio 构造 stdio 适配器。
func NewStdio(reader io.Reader, writer io.Writer) *Stdio {
	return &Stdio{reader: reader, writer: writer}
}

// Name 实现 Adapter。
func (a *Stdio) Name() string { return "stdio" }

type stdioLine struct {
	Type     string    `json:"type"`
	Code     string    `json:"code,omitempty"`
	Error    string    `json:"error,omitempty"`
	Reply    *Reply    `json:"reply,omitempty"`
	Result   *Result   `json:"result,omitempty"`
	Envelope *Envelope `json:"envelope,omitempty"`
}

// Run 逐行读取事件直到 EOF 或 ctx 取消。
func (a *Stdio) Run(ctx context.Context, handler Handler) error {
	scanner := bufio.NewScanner(a.reader)
	scanner.Buffer(make([]byte, 64*1024), MaxEventBytes)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		envelope, err := ParseEnvelope(line)
		if err != nil {
			a.write(stdioLine{Type: "error", Code: CodeMessageInvalid, Error: err.Error()})
			continue
		}
		handler(envelope)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("channel: read stdio event: %w", err)
	}
	return nil
}

// Send 把回复写成一行 JSON 并返回成功（本地管道不存在真实投递不确定性）。
func (a *Stdio) Send(_ context.Context, reply Reply) (Result, error) {
	a.mu.Lock()
	a.sent++
	channelID := fmt.Sprintf("stdio-%d", a.sent)
	a.mu.Unlock()

	result := Sent(channelID)
	replyCopy := reply
	if err := a.write(stdioLine{Type: "reply", Reply: &replyCopy, Result: &result}); err != nil {
		return Failed(CodeSendFailed, 0), nil
	}
	return result, nil
}

// write 序列化并写出一行 JSON。
func (a *Stdio) write(line stdioLine) error {
	encoded, err := json.Marshal(line)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := fmt.Fprintf(a.writer, "%s\n", encoded); err != nil {
		return err
	}
	return nil
}
