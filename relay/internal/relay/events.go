package relay

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// 轮询参数：批量上限与默认回看窗口（docs/api-reference.md 4.15）。
const (
	eventBatchLimit      = 50
	defaultEventLookback = 24 * time.Hour
)

// EventPoller 主动轮询各站点的 /events 端点：按 event_id 去重落库，成功后推进游标。
//
// 语义约束（docs/adr/0003-relay-outbound-polling.md）：
//   - 事件不保证恰好一次：重复投递由 site_events 主键兜底；
//   - 游标只在事件全部落库后前移，失败时保持原值，下次从同一位置继续；
//   - 停机超过插件回溯窗口时无法补齐，只记录缺口告警（日志），不静默跳段。
type EventPoller struct {
	store    *store.Store
	cipher   *secret.Cipher
	cfg      config.Config
	logger   *slog.Logger
	factory  ClientFactory
	interval time.Duration
	lookback time.Duration
	now      func() time.Time
	runtime  func() config.Runtime
	failures int
}

// NewEventPoller 构造轮询器；interval<=0 时使用配置的 SITE_EVENTS_POLL_SECONDS（默认 60s）。
func NewEventPoller(
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	factory ClientFactory,
	runtime ...func() config.Runtime,
) *EventPoller {
	if logger == nil {
		logger = slog.Default()
	}
	if factory == nil {
		factory = defaultClientFactory(cfg)
	}
	interval := time.Duration(cfg.SiteEventPollSeconds) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	return &EventPoller{
		store:    st,
		cipher:   cipher,
		cfg:      cfg,
		logger:   logger,
		factory:  factory,
		interval: interval,
		lookback: defaultEventLookback,
		now:      time.Now,
		runtime:  firstRuntime(runtime...),
	}
}

// Run 启动轮询循环：立即执行一次，之后按当前配置的间隔周期执行（支持热更新）。
func (p *EventPoller) Run(ctx context.Context) {
	for {
		p.runPoll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(p.nextInterval()):
		}
	}
}

// nextInterval 在连续失败时指数退避（上限 30 分钟），避免每分钟刷同一条错误。
func (p *EventPoller) nextInterval() time.Duration {
	base := p.currentInterval()
	if p.failures <= 0 {
		return base
	}
	multiplier := 1 << uint(minInt(p.failures, 5))
	delay := base * time.Duration(multiplier)
	if delay > 30*time.Minute {
		delay = 30 * time.Minute
	}
	return delay
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// currentInterval 返回当前轮询间隔（热更新后下一次循环生效）。
func (p *EventPoller) currentInterval() time.Duration {
	if p.runtime != nil {
		seconds := p.runtime().SiteEventPollSeconds
		if seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return p.interval
}

func firstRuntime(fns ...func() config.Runtime) func() config.Runtime {
	if len(fns) > 0 {
		return fns[0]
	}
	return nil
}

func (p *EventPoller) runPoll(ctx context.Context) {
	stored, err := p.PollOnce(ctx)
	if err != nil {
		p.failures++
		// 首次失败与每 10 次失败告警一次；其余降为 debug，避免日志刷屏。
		if p.failures == 1 || p.failures%10 == 0 {
			p.logger.Warn("site events poll failed",
				"event", "site.events_poll_failed", "failures", p.failures,
				"next_interval_seconds", int(p.nextInterval().Seconds()),
				"error_code", wpclient.CodeOf(err), "error", err.Error())
		} else {
			p.logger.Debug("site events poll failed",
				"event", "site.events_poll_failed", "failures", p.failures, "error", err.Error())
		}
		return
	}
	p.failures = 0
	if stored > 0 {
		p.logger.Info("site events stored",
			"event", "site.events_polled", "count", stored,
			"interval_seconds", int(p.currentInterval().Seconds()))
	}
}

// PollOnce 对所有 active 站点轮询一次，返回本次新落库的事件总数。
func (p *EventPoller) PollOnce(ctx context.Context) (int, error) {
	sites, err := p.store.ListActiveSites(ctx, 100)
	if err != nil {
		return 0, err
	}
	total := 0
	var firstErr error
	for _, site := range sites {
		stored, err := p.pollSite(ctx, site)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("site %d: %w", site.ID, err)
			}
			p.logger.Warn("site events poll failed",
				"event", "site.events_poll_failed", "site_id", site.ID,
				"error_code", wpclient.CodeOf(err), "error", err.Error())
			continue
		}
		total += stored
	}
	return total, firstErr
}

// pollSite 轮询单个站点：读取游标 → 拉取事件 → 去重落库 → 推进游标。
func (p *EventPoller) pollSite(ctx context.Context, site store.Site) (int, error) {
	username, appPassword, err := openCredential(p.cipher, site)
	if err != nil {
		return 0, err
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		return 0, err
	}

	since, ok, err := p.store.GetSiteEventCursor(ctx, site.ID)
	if err != nil {
		return 0, err
	}
	if !ok || since == "" {
		// 插件对 since 严格校验为 YYYY-MM-DDTHH:MM:SSZ（秒级，不带毫秒）。
		since = p.now().UTC().Add(-p.lookback).Format("2006-01-02T15:04:05Z")
	}

	list, err := client.ListEvents(ctx, wpclient.ListEventsParams{Since: since, Limit: eventBatchLimit})
	if err != nil {
		return 0, err
	}

	inserted := 0
	for _, event := range list.Items {
		if event.EventID == "" || event.Type == "" {
			p.logger.Warn("skip malformed site event",
				"event", "site.events_poll_failed", "site_id", site.ID, "reason", "missing event_id or type")
			continue
		}
		ok, err := p.store.InsertSiteEvent(ctx, store.InsertSiteEventInput{
			EventID:    event.EventID,
			SiteID:     site.ID,
			EventType:  event.Type,
			ObjectType: event.Object.Type,
			ObjectID:   strconv.FormatInt(event.Object.ID, 10),
			OccurredAt: event.OccurredAt,
			Summary:    event.Summary,
			ReceivedAt: p.now().UTC().Format(timeFormat),
		})
		if err != nil {
			return inserted, err
		}
		if ok {
			inserted++
		}
	}

	next := list.NextSince
	if next == "" {
		// 插件未返回 next_since 属于契约异常；保持原游标并等待下一次，避免静默跳段。
		return inserted, fmt.Errorf("missing next_since for site %d", site.ID)
	}
	if err := p.store.SaveSiteEventCursor(ctx, site.ID, next, p.now().UTC().Format(timeFormat)); err != nil {
		return inserted, err
	}
	return inserted, nil
}
