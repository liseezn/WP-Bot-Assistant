// Package channelrt 负责真实通道适配器的运行时启停：管理台点一下即可启动/停止，
// 不需要改环境变量或重启 Relay。
//
// 约束：
//   - 同一时刻最多一个适配器实例；Start/Stop 串行化；
//   - 适配器构造失败（缺凭据/权限过宽）立即返回错误，不进入运行态；
//   - Stop 会取消适配器上下文并等待退出（超时返回错误），不会杀进程；
//   - 运行期错误记录在 LastError，管理台可见。
package channelrt

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
)

// BuildFunc 构造一个新的 Bridge（每次启动都重新读取凭据文件）。
type BuildFunc func() (*relay.Bridge, error)

// Supervisor 管理单个通道适配器的生命周期。
type Supervisor struct {
	build  BuildFunc
	logger *slog.Logger

	mu                sync.Mutex
	runCtx            context.Context
	cancel            context.CancelFunc
	done              chan struct{}
	running           bool
	lastErr           string
	credentialExpired bool
}

// New 构造 Supervisor；parent 只用于推导运行上下文（测试可传 context.Background）。
func New(parent context.Context, build BuildFunc, logger *slog.Logger) (*Supervisor, error) {
	if parent == nil {
		parent = context.Background()
	}
	if build == nil {
		return nil, errors.New("channelrt: build func is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Supervisor{build: build, logger: logger, runCtx: parent}, nil
}

// Start 启动适配器；已在运行返回 nil（幂等）。
func (s *Supervisor) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	bridge, err := s.build()
	if err != nil {
		s.lastErr = err.Error()
		s.logger.Warn("channel start failed", "event", "channel.start_failed", "error", err)
		return err
	}
	runCtx, cancel := context.WithCancel(s.runCtx)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.running = true
	s.lastErr = ""
	s.credentialExpired = false
	go func() {
		err := bridge.Run(runCtx)
		close(done)
		s.mu.Lock()
		s.running = false
		s.cancel = nil
		s.done = nil
		if err != nil && runCtx.Err() == nil {
			s.lastErr = err.Error()
			if errors.Is(err, relay.ErrSessionExpired) {
				s.credentialExpired = true
				s.lastErr = "会话已过期，请重新扫码登录"
			}
		}
		s.mu.Unlock()
		if err != nil && runCtx.Err() == nil {
			if errors.Is(err, relay.ErrSessionExpired) {
				s.logger.Error("channel credential expired (re-scan required)",
					"event", "channel.credential_expired_terminal", "error", err)
			} else {
				s.logger.Error("channel stopped unexpectedly",
					"event", "channel.adapter_stopped", "error", err)
			}
		}
	}()
	return nil
}

// CredentialExpired 报告是否处于“会话过期，需要重新扫码”的终态。
func (s *Supervisor) CredentialExpired() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.credentialExpired
}

// Stop 停止适配器并等待退出；未运行返回 nil。
func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	done := s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.New("channelrt: adapter shutdown timeout")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Running 报告适配器是否运行中。
func (s *Supervisor) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// LastError 返回最近一次启动/运行错误（空字符串表示无）。
func (s *Supervisor) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}
