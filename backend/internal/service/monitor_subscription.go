package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const monitorSubscriptionBucket = 5 * time.Minute

var ErrMonitorSubscriptionUnavailable = infraerrors.Forbidden("MONITOR_SUBSCRIPTION_UNAVAILABLE", "this group is not available for monitoring")

type MonitorSubscriptionOptions struct {
	Warning  bool   `json:"warning"`
	Critical bool   `json:"critical"`
	Price    bool   `json:"price"`
	Locale   string `json:"locale"`
}

type MonitorSubscription struct {
	MonitorSubscriptionOptions
	UserID       int64                    `json:"-"`
	GroupID      int64                    `json:"group_id"`
	SubscribedAt time.Time                `json:"subscribed_at"`
	State        MonitorSubscriptionState `json:"-"`
}

type MonitorSubscriptionState struct {
	LastSlot   time.Time          `json:"last_slot"`
	Alert      string             `json:"alert"`
	PriceHash  string             `json:"price_hash"`
	PriceRates *MonitorPriceRates `json:"price_rates,omitempty"`
}

type MonitorPriceRates struct {
	Group     float64 `json:"group"`
	Effective float64 `json:"effective"`
}

type MonitorPriceSnapshot struct {
	Hash      string
	GroupName string
	Rates     MonitorPriceRates
}

type MonitorPriceChange struct {
	GroupName string             `json:"group_name"`
	Before    *MonitorPriceRates `json:"before,omitempty"`
	After     MonitorPriceRates  `json:"after"`
}

type MonitorSubscriptionEvent struct {
	Kind        string
	At          time.Time
	PriceChange *MonitorPriceChange
}

// State and outbox inserts commit together. Callbacks must not log message bodies
// or upstream errors. Delivery holds ownership until SMTP acceptance and ack;
// a crash between those two operations can still redeliver (at-least-once).
type MonitorSubscriptionRepository interface {
	ListMonitorSubscriptions(context.Context, int64) ([]MonitorSubscription, error)
	SaveMonitorSubscription(context.Context, MonitorSubscription) error
	DeleteMonitorSubscription(context.Context, int64, int64) error
	MonitorSubscriptionGroups(context.Context) ([]int64, error)
	ProcessMonitorSubscriptions(context.Context, int64, func(*MonitorSubscription) ([]MonitorSubscriptionEvent, error)) error
	MonitorPriceSnapshot(context.Context, int64, int64) (MonitorPriceSnapshot, error)
	ConfirmMonitorFailure(context.Context, int64, time.Time, func() (bool, error)) (bool, error)
	DeliverMonitorEmail(context.Context, func(context.Context, MonitorSubscription, MonitorSubscriptionEvent) error) (bool, error)
}

type monitorSubscriptionAccess interface {
	GetAvailableGroups(context.Context, int64) ([]Group, error)
}
type monitorSubscriptionUsers interface {
	GetByID(context.Context, int64) (*User, error)
}
type monitorSubscriptionMailer interface {
	SendEmail(context.Context, string, string, string) error
}

type monitorSubscriptionSettings interface {
	channelMonitorRuntimeReader
	GetFrontendURL(context.Context) string
}

type MonitorSubscriptionService struct {
	repo     MonitorSubscriptionRepository
	monitor  *ChannelMonitorV2Service
	groups   *PelicanGroupTestService
	access   monitorSubscriptionAccess
	users    monitorSubscriptionUsers
	mail     monitorSubscriptionMailer
	settings monitorSubscriptionSettings
	now      func() time.Time
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

func (s *MonitorSubscriptionService) allowed(ctx context.Context, userID, groupID int64) (*Group, *User, error) {
	user, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, nil, ErrMonitorSubscriptionUnavailable
	}
	if err != nil {
		return nil, nil, err
	}
	if user == nil || user.Status != StatusActive {
		return nil, nil, ErrMonitorSubscriptionUnavailable
	}
	address, err := mail.ParseAddress(user.Email)
	if err != nil || address.Address != user.Email {
		return nil, nil, ErrMonitorSubscriptionUnavailable
	}
	groups, err := s.access.GetAvailableGroups(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := s.monitor.GetConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	if cfg == nil || !cfg.Enabled {
		return nil, nil, ErrMonitorSubscriptionUnavailable
	}
	for _, group := range groups {
		if group.ID != groupID || group.Status != StatusActive {
			continue
		}
		if len(cfg.GroupIDs) > 0 && !containsMonitorGroup(cfg.GroupIDs, groupID) {
			break
		}
		for _, p := range cfg.Platforms {
			if p.Enabled && (p.Platform == group.Platform || group.Platform == PlatformComposite) {
				return &group, user, nil
			}
		}
	}
	return nil, nil, ErrMonitorSubscriptionUnavailable
}

func containsMonitorGroup(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func (s *MonitorSubscriptionService) List(ctx context.Context, userID int64) ([]MonitorSubscription, error) {
	return s.repo.ListMonitorSubscriptions(ctx, userID)
}

func (s *MonitorSubscriptionService) Save(ctx context.Context, userID, groupID int64, opts MonitorSubscriptionOptions) (*MonitorSubscription, error) {
	if !opts.Warning && !opts.Critical && !opts.Price {
		return nil, infraerrors.BadRequest("MONITOR_SUBSCRIPTION_EMPTY", "select at least one notification")
	}
	if opts.Locale != "en" {
		opts.Locale = "zh"
	}
	if _, _, err := s.allowed(ctx, userID, groupID); err != nil {
		return nil, err
	}
	price, err := s.repo.MonitorPriceSnapshot(ctx, userID, groupID)
	if err != nil {
		return nil, err
	}
	sub := MonitorSubscription{MonitorSubscriptionOptions: opts, UserID: userID, GroupID: groupID, SubscribedAt: s.now().UTC(), State: MonitorSubscriptionState{PriceHash: price.Hash, PriceRates: &price.Rates}}
	if err := s.repo.SaveMonitorSubscription(ctx, sub); err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *MonitorSubscriptionService) Delete(ctx context.Context, userID, groupID int64) error {
	// Unsubscribe remains possible after access is revoked or monitoring is disabled.
	return s.repo.DeleteMonitorSubscription(ctx, userID, groupID)
}

// Evaluate only finalized, sufficiently sampled five-minute cells. Missing/grey
// cells break a pair; old history before opting in never raises an alert.
func monitorSubscriptionHealth(sub *MonitorSubscription, buckets []ChannelMonitorV2TrendPoint, through, now time.Time, confirmed bool) ([]MonitorSubscriptionEvent, bool) {
	byTime := make(map[time.Time]ChannelMonitorV2TrendPoint)
	for _, b := range buckets {
		at := b.BucketStart
		if at.IsZero() || at.Before(sub.SubscribedAt) || at.Add(monitorSubscriptionBucket).After(through) || at.Add(monitorSubscriptionBucket).After(now) {
			continue
		}
		byTime[at.UTC()] = b
	}
	var latest time.Time
	for at := range byTime {
		if at.After(latest) {
			latest = at
		}
	}
	if latest.IsZero() || !latest.After(sub.State.LastSlot) || now.Sub(latest) > 3*monitorSubscriptionBucket {
		return nil, false
	}
	last := byTime[latest]
	previous, consecutive := byTime[latest.Add(-monitorSubscriptionBucket)]
	state := last.Health.Overall
	sampled := func(b ChannelMonitorV2TrendPoint) bool {
		return b.Metrics.RequestCount > 0 && b.Metrics.RequestCount >= b.Health.MinimumSample && b.Health.Overall != "unknown"
	}
	if !sampled(last) {
		sub.State.LastSlot = latest
		return nil, false
	}
	pair := consecutive && sampled(previous) && previous.Health.Overall == state
	if sub.Critical && pair && state == "critical" && sub.State.Alert != "critical" && !confirmed {
		return nil, true
	}
	sub.State.LastSlot = latest
	var kind string
	switch {
	case state == "healthy":
		if sub.Critical && sub.State.Alert == "critical" {
			kind = "recovery"
		}
		sub.State.Alert = ""
	case pair && state == "critical" && sub.Critical && confirmed && sub.State.Alert != "critical":
		sub.State.Alert, kind = "critical", "critical"
	case pair && state == "warning" && sub.Warning && sub.State.Alert == "":
		sub.State.Alert, kind = "warning", "warning"
	}
	if kind == "" {
		return nil, false
	}
	return []MonitorSubscriptionEvent{{Kind: kind, At: latest.Add(monitorSubscriptionBucket)}}, false
}

func (s *MonitorSubscriptionService) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	var workers sync.WaitGroup
	run := func(interval time.Duration, cycle func(context.Context) error) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				if err := cycle(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("monitor subscription cycle failed", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	run(time.Minute, s.RunOnce)
	run(5*time.Second, s.deliverPending)
	go func() { workers.Wait(); close(s.done) }()
}

func (s *MonitorSubscriptionService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *MonitorSubscriptionService) RunOnce(ctx context.Context) error {
	if !s.settings.GetChannelMonitorRuntime(ctx).GroupStatisticsActive() {
		return nil
	}
	ids, err := s.repo.MonitorSubscriptionGroups(ctx)
	if err != nil {
		return err
	}
	// Bound concurrent upstream checks; a slow group cannot stall every subscriber.
	jobs := make(chan int64)
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for id := range jobs {
				if ctx.Err() != nil {
					continue
				}
				groupCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				err := s.processGroup(groupCtx, id)
				cancel()
				if err != nil && ctx.Err() == nil {
					slog.Warn("monitor subscription group failed", "group_id", id, "error", err)
				}
			}
		}()
	}
	for _, id := range ids {
		select {
		case jobs <- id:
		case <-ctx.Done():
		}
	}
	close(jobs)
	workers.Wait()
	return ctx.Err()
}

func (s *MonitorSubscriptionService) deliverPending(ctx context.Context) error {
	if !s.settings.GetChannelMonitorRuntime(ctx).GroupStatisticsActive() {
		return nil
	}
	for range 100 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		found, err := s.repo.DeliverMonitorEmail(ctx, s.deliver)
		if err != nil {
			return err
		}
		if !found {
			break
		}
	}
	return nil
}

func (s *MonitorSubscriptionService) processGroup(ctx context.Context, groupID int64) error {
	now := s.now().UTC()
	cfg, err := s.monitor.GetConfig(ctx)
	if err != nil {
		return err
	}
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	filter, _ := s.monitor.ParseFilter("90m", nil, nil, []int64{groupID})
	matrix, err := s.monitor.repo.GetMatrix(ctx, filter, *cfg, ChannelMonitorV2GroupByPlatformGroup, true)
	if err != nil {
		return err
	}
	var buckets []ChannelMonitorV2TrendPoint
	if matrix != nil {
		// Composite groups can have a card per platform. Do not silently ignore
		// all but the first: the worst sampled platform cell represents the group.
		slots := map[time.Time]ChannelMonitorV2TrendPoint{}
		rank := map[string]int{"unknown": 0, "healthy": 1, "warning": 2, "critical": 3}
		for _, row := range matrix.Items {
			if row.GroupID == nil || *row.GroupID != groupID {
				continue
			}
			for _, cell := range row.Buckets {
				at := cell.BucketStart.UTC()
				old, ok := slots[at]
				if !ok || rank[cell.Health.Overall] > rank[old.Health.Overall] {
					slots[at] = cell
				}
			}
		}
		for _, cell := range slots {
			buckets = append(buckets, cell)
		}
	}
	return s.repo.ProcessMonitorSubscriptions(ctx, groupID, func(sub *MonitorSubscription) ([]MonitorSubscriptionEvent, error) {
		group, _, err := s.allowed(ctx, sub.UserID, groupID)
		if errors.Is(err, ErrMonitorSubscriptionUnavailable) {
			sub.State = MonitorSubscriptionState{}
			sub.SubscribedAt = now
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		events := []MonitorSubscriptionEvent{}
		if sub.Price {
			price, err := s.repo.MonitorPriceSnapshot(ctx, sub.UserID, groupID)
			if err != nil {
				return nil, err
			}
			if sub.State.PriceHash != "" && sub.State.PriceHash != price.Hash {
				events = append(events, MonitorSubscriptionEvent{Kind: "price", At: now, PriceChange: &MonitorPriceChange{GroupName: price.GroupName, Before: sub.State.PriceRates, After: price.Rates}})
			}
			sub.State.PriceHash = price.Hash
			sub.State.PriceRates = &price.Rates
		}
		if matrix == nil {
			return events, nil
		}
		health, needsProbe := monitorSubscriptionHealth(sub, buckets, matrix.Coverage.DataThrough, now, false)
		if needsProbe {
			// One confirmation per group and completed cell, shared by all subscribers
			// and replicas. A missing model or a successful request never means outage.
			slot := now.Truncate(monitorSubscriptionBucket)
			failed, err := s.repo.ConfirmMonitorFailure(ctx, groupID, slot, func() (bool, error) { return s.confirm(ctx, group, cfg, filter) })
			if err != nil {
				return nil, err
			}
			if failed {
				health, _ = monitorSubscriptionHealth(sub, buckets, matrix.Coverage.DataThrough, now, true)
			}
			if !failed { // Mark this observation consumed without fabricating an alert.
				copy := *sub
				copy.Critical = false
				_, _ = monitorSubscriptionHealth(&copy, buckets, matrix.Coverage.DataThrough, now, false)
				sub.State.LastSlot = copy.State.LastSlot
			}
		}
		return append(events, health...), nil
	})
}

func (s *MonitorSubscriptionService) confirm(ctx context.Context, group *Group, cfg *ChannelMonitorV2Config, filter ChannelMonitorV2Filter) (failed bool, err error) {
	model, effort := "", ""
	for _, p := range cfg.CandyProbes {
		if p.GroupID == group.ID && p.Enabled {
			model, effort = p.Model, p.ReasoningEffort
			break
		}
	}
	if model == "" {
		dims, err := s.monitor.repo.GetDimensions(ctx, filter, *cfg)
		if err != nil {
			return false, err
		}
		if dims != nil && len(dims.Models) > 0 {
			sort.Slice(dims.Models, func(i, j int) bool { return dims.Models[i].RequestCount > dims.Models[j].RequestCount })
			model = dims.Models[0].Value
		}
	}
	if model == "" || s.groups == nil {
		return false, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	// Select once and execute once: no per-subscriber requests or account retries.
	route, err := s.groups.router.route(probeCtx, group, model, map[int64]struct{}{})
	if err != nil {
		return false, err
	}
	defer route.release()
	defer func() {
		if recover() != nil {
			failed, err = false, fmt.Errorf("monitor confirmation interrupted")
		}
	}()
	sample, err := s.groups.runAccount(probeCtx, route.account.ID, route.model, &PelicanTestConfig{QuestionKind: ChannelMonitorV3ProbeQuestionKind, Prompt: "Reply with only the number 2.", ModelID: model, ReasoningEffort: effort, ParallelCount: 1})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return err != nil || sample == nil || sample.Status != "success" || strings.TrimSpace(sample.ResponseText) != "2", nil
}

func (s *MonitorSubscriptionService) deliver(ctx context.Context, sub MonitorSubscription, event MonitorSubscriptionEvent) error {
	if !s.settings.GetChannelMonitorRuntime(ctx).GroupStatisticsActive() {
		return fmt.Errorf("monitoring is paused")
	}
	group, user, err := s.allowed(ctx, sub.UserID, sub.GroupID)
	if errors.Is(err, ErrMonitorSubscriptionUnavailable) {
		return nil
	} // Drop revoked recipients.
	if err != nil {
		return err
	}
	if event.Kind == "price" && !sub.Price || event.Kind == "warning" && !sub.Warning || (event.Kind == "critical" || event.Kind == "recovery") && !sub.Critical {
		return nil
	}
	title, detail := monitorSubscriptionMessage(event.Kind, sub.Locale)
	name := html.EscapeString(group.Name)
	body := fmt.Sprintf("<h2>%s</h2><p>%s</p><p>%s</p><p>%s UTC</p><p>%s</p>", html.EscapeString(title), name, html.EscapeString(detail), event.At.UTC().Format("2006-01-02 15:04"), html.EscapeString(map[bool]string{true: "可在渠道状态页点击分组铃铛修改或取消订阅。", false: "Manage or cancel this subscription using the group bell on the channel status page."}[sub.Locale == "zh"]))
	if event.Kind == "price" {
		body = monitorPriceEmailBody(group.Name, event, sub.Locale, s.settings.GetFrontendURL(ctx))
	}
	return s.mail.SendEmail(ctx, user.Email, "SUB6 · "+title, body)
}

func monitorPriceEmailBody(name string, event MonitorSubscriptionEvent, locale, site string) string {
	zh := locale != "en"
	text := func(cn, en string) string {
		if zh {
			return cn
		}
		return en
	}
	_, detail := monitorSubscriptionMessage("price", locale)
	lines := []string{}
	if change := event.PriceChange; change != nil {
		name = change.GroupName
		format := func(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
		transition := func(before *float64, after float64) string {
			if before == nil {
				return text("未记录", "not recorded") + "→" + format(after)
			}
			if *before == after {
				return format(after) + text("（未变）", " (unchanged)")
			}
			return format(*before) + "→" + format(after)
		}
		var groupBefore, effectiveBefore *float64
		if change.Before != nil {
			groupBefore, effectiveBefore = &change.Before.Group, &change.Before.Effective
		}
		lines = append(lines, text("当前分组倍率：", "Current group multiplier: ")+transition(groupBefore, change.After.Group))
		if change.After.Effective != change.After.Group || (change.Before != nil && change.Before.Effective != change.Before.Group) {
			lines = append(lines, text("本账号生效倍率：", "Effective multiplier for your account: ")+transition(effectiveBefore, change.After.Effective))
		}
		if change.Before == nil {
			lines = append(lines, text("历史倍率未记录，以上为本次检测到的倍率。", "No previous multiplier was recorded; the values above were observed for this event."))
		} else if *change.Before == change.After {
			lines = append(lines, text("分组其他定价配置已变动，请查看当前价格。", "Other group pricing settings changed; please check current prices."))
		}
	} else {
		lines = append(lines, detail)
	}
	var body strings.Builder
	body.WriteString("<h3>" + html.EscapeString(name) + "</h3>")
	for _, line := range lines {
		body.WriteString("<p>" + html.EscapeString(line) + "</p>")
	}
	if target := monitorSubscriptionSiteURL(site); target != "" {
		body.WriteString("<p>" + text("请及时关注渠道状态：", "Please check channel status: ") + `<a href="` + html.EscapeString(target) + `">` + text("当前站点", "Current site") + "</a></p>")
	} else {
		body.WriteString("<p>" + text("请及时关注渠道状态：请登录当前站点查看。", "Please sign in to the current site to check channel status.") + "</p>")
	}
	body.WriteString("<p>" + event.At.UTC().Format("2006-01-02 15:04") + " UTC</p><p>" + text("可在渠道状态页点击分组铃铛修改或取消订阅。", "Manage or cancel this subscription using the group bell on the channel status page.") + "</p>")
	return body.String()
}

func monitorSubscriptionSiteURL(site string) string {
	u, err := url.Parse(strings.TrimSpace(site))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/monitor"
	u.RawPath, u.RawQuery, u.Fragment = "", "", ""
	u.ForceQuery = false
	return u.String()
}

func monitorSubscriptionMessage(kind, locale string) (string, string) {
	if locale == "en" {
		switch kind {
		case "warning":
			return "Group warning", "Two consecutive completed five-minute samples are yellow."
		case "critical":
			return "Group outage confirmed", "Two consecutive completed five-minute samples are red and an additional test request failed or returned an abnormal answer."
		case "recovery":
			return "Group recovered", "Sampling has returned to green after the reported outage."
		default:
			return "Group pricing changed", "The group's pricing configuration or your group rate changed. Check current prices before your next request."
		}
	}
	switch kind {
	case "warning":
		return "分组黄色提醒", "时段内采样详情连续两个已完成的 5 分钟采样格为黄色。"
	case "critical":
		return "分组异常确认", "时段内采样详情连续两个已完成的 5 分钟采样格为红色，额外测试请求不通或返回异常。"
	case "recovery":
		return "分组已恢复", "此前通知的异常分组已恢复绿色采样。"
	default:
		return "分组价格变动", "分组定价配置或本账号分组倍率已变动，请在下次请求前查看当前价格。"
	}
}
