package channel

import (
	"context"
	"log/slog"
	"math"
	"time"
)

// Sender 按 docs/channel-contract.md 6.5 的规则投递回复：
// 可重试错误指数退避 + 抖动、遵守 Retry-After；unknown 不重试；永久失败立即返回。
type Sender struct {
	adapter        Adapter
	logger         *slog.Logger
	maxAttempts    int
	baseDelay      time.Duration
	multiplier     float64
	jitterFraction float64
	maxWait        time.Duration
	sleep          func(context.Context, time.Duration) error
	rand           func() float64
}

// SenderOptions 是 Sender 的构造参数；零值使用占位默认值。
type SenderOptions struct {
	Adapter Adapter
	Logger  *slog.Logger
	// MaxAttempts 是最多尝试次数（含首次），默认 5。
	MaxAttempts int
	// BaseDelay 是首次重试等待，默认 1 秒。
	BaseDelay time.Duration
	// Multiplier 是退避倍数，默认 2。
	Multiplier float64
	// JitterFraction 是抖动比例（±），默认 0.2。
	JitterFraction float64
	// MaxWait 是单次等待上限，超过按最终失败处理，默认 300 秒。
	MaxWait time.Duration
	// Sleep 可注入等待实现（测试用），默认基于 timer 并响应 ctx。
	Sleep func(context.Context, time.Duration) error
	// Rand 可注入随机源（测试用），返回 [0,1)。
	Rand func() float64
}

// NewSender 构造发送器。
func NewSender(opts SenderOptions) *Sender {
	sender := &Sender{
		adapter:        opts.Adapter,
		logger:         opts.Logger,
		maxAttempts:    opts.MaxAttempts,
		baseDelay:      opts.BaseDelay,
		multiplier:     opts.Multiplier,
		jitterFraction: opts.JitterFraction,
		maxWait:        opts.MaxWait,
		sleep:          opts.Sleep,
		rand:           opts.Rand,
	}
	if sender.logger == nil {
		sender.logger = slog.Default()
	}
	if sender.maxAttempts <= 0 {
		sender.maxAttempts = 5
	}
	if sender.baseDelay <= 0 {
		sender.baseDelay = time.Second
	}
	if sender.multiplier < 1 {
		sender.multiplier = 2
	}
	if sender.jitterFraction < 0 || sender.jitterFraction > 1 {
		sender.jitterFraction = 0.2
	}
	if sender.maxWait <= 0 {
		sender.maxWait = 300 * time.Second
	}
	if sender.sleep == nil {
		sender.sleep = sleepContext
	}
	if sender.rand == nil {
		sender.rand = func() float64 { return 0 }
	}
	return sender
}

// Send 投递一次回复。业务失败通过 Result 表达并返回 nil error；
// 只有进程内失败（ctx 取消）才返回 error。
func (s *Sender) Send(ctx context.Context, reply Reply) (Result, error) {
	if s.adapter == nil {
		return Failed(CodeSendFailed, 0), ErrClosed
	}
	if err := reply.Validate(); err != nil {
		s.logger.Warn("channel reply rejected",
			"event", "channel.reply_invalid",
			"request_id", reply.RequestID,
			"error_code", CodeMessageInvalid,
			"reason", err.Error(),
		)
		return Failed(CodeMessageInvalid, 0), nil
	}

	var last Result
	for attempt := 1; ; attempt++ {
		result, err := s.adapter.Send(ctx, reply)
		if err != nil {
			if ctx.Err() != nil {
				return last, ctx.Err()
			}
			// 适配器违反契约返回了进程内错误：按可重试发送失败处理。
			code := CodeSendFailed
			last = Result{Result: OutcomeFailed, ErrorCode: &code}
		} else {
			last = result
			if result.Result == OutcomeSent {
				return result, nil
			}
			if result.Result == OutcomeUnknown {
				// 已发出但无法确认：不自动重发，避免重复推送确认码。
				s.logger.Warn("channel send result unknown",
					"event", "channel.send_unknown",
					"request_id", reply.RequestID,
					"attempt", attempt,
					"delivered_segments", result.DeliveredSegments,
				)
				return result, nil
			}
		}

		code := last.ErrorCodeOf()
		if code == "" {
			code = CodeSendFailed
			last.ErrorCode = &code
		}
		retryable := retryableResult(last)
		if !retryable || attempt >= s.maxAttempts {
			s.logger.Warn("channel send failed",
				"event", "channel.send_failed",
				"request_id", reply.RequestID,
				"attempt", attempt,
				"error_code", code,
				"retryable", retryable,
				"delivered_segments", last.DeliveredSegments,
			)
			return last, nil
		}

		wait := last.RetryAfter()
		if wait <= 0 {
			wait = s.backoff(attempt)
		}
		if wait > s.maxWait {
			s.logger.Warn("channel retry wait exceeds limit",
				"event", "channel.send_failed",
				"request_id", reply.RequestID,
				"attempt", attempt,
				"error_code", code,
				"retry_after_ms", wait.Milliseconds(),
			)
			return last, nil
		}
		s.logger.Warn("channel send retry scheduled",
			"event", "channel.retry_scheduled",
			"request_id", reply.RequestID,
			"attempt", attempt,
			"wait_ms", wait.Milliseconds(),
			"error_code", code,
		)
		if err := s.sleep(ctx, wait); err != nil {
			return last, err
		}
	}
}

// retryableResult 判断失败结果是否可自动重试。
func retryableResult(result Result) bool {
	if result.Result != OutcomeFailed {
		return false
	}
	return RetryableCode(result.ErrorCodeOf())
}

// backoff 计算第 attempt 次重试的等待时间（指数退避 ± 抖动）。
func (s *Sender) backoff(attempt int) time.Duration {
	delay := float64(s.baseDelay) * math.Pow(s.multiplier, float64(attempt-1))
	factor := 1 + (s.rand()*2-1)*s.jitterFraction
	delay *= factor
	if delay <= 0 {
		return 0
	}
	return time.Duration(delay)
}

// sleepContext 等待指定时长，ctx 取消时提前返回错误。
func sleepContext(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
