//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMonitorSubscriptionHealthTransitions(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cell := func(minutes int, health string) ChannelMonitorV2TrendPoint {
		return ChannelMonitorV2TrendPoint{BucketStart: now.Add(time.Duration(minutes) * time.Minute), Metrics: ChannelMonitorV2Metric{RequestCount: 50}, Health: ChannelMonitorV2Health{Overall: health, MinimumSample: 50}}
	}
	tests := []struct {
		name      string
		cells     []ChannelMonitorV2TrendPoint
		confirmed bool
		want      string
		probe     bool
	}{
		{"one red", []ChannelMonitorV2TrendPoint{cell(-5, "critical")}, false, "", false},
		{"two red require request", []ChannelMonitorV2TrendPoint{cell(-10, "critical"), cell(-5, "critical")}, false, "", true},
		{"confirmed red", []ChannelMonitorV2TrendPoint{cell(-10, "critical"), cell(-5, "critical")}, true, "critical", false},
		{"two yellow", []ChannelMonitorV2TrendPoint{cell(-10, "warning"), cell(-5, "warning")}, false, "warning", false},
		{"missing cell breaks pair", []ChannelMonitorV2TrendPoint{cell(-15, "critical"), cell(-5, "critical")}, true, "", false},
		{"grey breaks pair", []ChannelMonitorV2TrendPoint{cell(-10, "unknown"), cell(-5, "critical")}, true, "", false},
		{"mixed colors", []ChannelMonitorV2TrendPoint{cell(-10, "warning"), cell(-5, "critical")}, true, "", false},
		{"partial cell ignored", []ChannelMonitorV2TrendPoint{cell(-5, "critical"), cell(0, "critical")}, true, "", false},
		{"stale samples ignored", []ChannelMonitorV2TrendPoint{cell(-25, "critical"), cell(-20, "critical")}, true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sub := MonitorSubscription{MonitorSubscriptionOptions: MonitorSubscriptionOptions{Warning: true, Critical: true, Price: true}, SubscribedAt: now.Add(-time.Hour)}
			events, probe := monitorSubscriptionHealth(&sub, tt.cells, now, now, tt.confirmed)
			require.Equal(t, tt.probe, probe)
			if tt.want == "" {
				require.Empty(t, events)
			} else {
				require.Len(t, events, 1)
				require.Equal(t, tt.want, events[0].Kind)
			}
		})
	}
	sub := MonitorSubscription{MonitorSubscriptionOptions: MonitorSubscriptionOptions{Critical: true}, SubscribedAt: now.Add(-time.Hour)}
	red := []ChannelMonitorV2TrendPoint{cell(-10, "critical"), cell(-5, "critical")}
	events, _ := monitorSubscriptionHealth(&sub, red, now, now, true)
	require.Len(t, events, 1)
	events, probe := monitorSubscriptionHealth(&sub, red, now, now, true)
	require.Empty(t, events)
	require.False(t, probe)
	events, _ = monitorSubscriptionHealth(&sub, []ChannelMonitorV2TrendPoint{cell(0, "healthy")}, now.Add(5*time.Minute), now.Add(5*time.Minute), false)
	require.Len(t, events, 1)
	require.Equal(t, "recovery", events[0].Kind)
	events, _ = monitorSubscriptionHealth(&sub, []ChannelMonitorV2TrendPoint{cell(5, "healthy")}, now.Add(10*time.Minute), now.Add(10*time.Minute), false)
	require.Empty(t, events)
}

func TestMonitorSubscriptionDoesNotAlertBeforeSubscriptionOrWithoutSamples(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	sub := MonitorSubscription{MonitorSubscriptionOptions: MonitorSubscriptionOptions{Critical: true}, SubscribedAt: now.Add(-7 * time.Minute)}
	cells := []ChannelMonitorV2TrendPoint{
		{BucketStart: now.Add(-10 * time.Minute), Metrics: ChannelMonitorV2Metric{RequestCount: 50}, Health: ChannelMonitorV2Health{Overall: "critical", MinimumSample: 50}},
		{BucketStart: now.Add(-5 * time.Minute), Metrics: ChannelMonitorV2Metric{RequestCount: 50}, Health: ChannelMonitorV2Health{Overall: "critical", MinimumSample: 50}},
	}
	events, probe := monitorSubscriptionHealth(&sub, cells, now, now, true)
	require.Empty(t, events)
	require.False(t, probe)
	sub.SubscribedAt = now.Add(-time.Hour)
	sub.State = MonitorSubscriptionState{}
	cells[0].Metrics.RequestCount = 1
	events, probe = monitorSubscriptionHealth(&sub, cells, now, now, true)
	require.Empty(t, events)
	require.False(t, probe)
	sub.State = MonitorSubscriptionState{}
	cells[0].Metrics.RequestCount = 50
	events, probe = monitorSubscriptionHealth(&sub, cells, now.Add(-6*time.Minute), now, true)
	require.Empty(t, events)
	require.False(t, probe)
}

type subscriptionTestRepo struct {
	MonitorSubscriptionRepository
	saved      *MonitorSubscription
	hash       string
	price      MonitorPriceSnapshot
	current    MonitorSubscription
	events     []MonitorSubscriptionEvent
	confirmed  bool
	probeCalls int
}

func (r *subscriptionTestRepo) ProcessMonitorSubscriptions(_ context.Context, _ int64, fn func(*MonitorSubscription) ([]MonitorSubscriptionEvent, error)) error {
	events, err := fn(&r.current)
	r.events = append(r.events, events...)
	return err
}
func (r *subscriptionTestRepo) ConfirmMonitorFailure(_ context.Context, _ int64, _ time.Time, _ func() (bool, error)) (bool, error) {
	r.probeCalls++
	return r.confirmed, nil
}

func (r *subscriptionTestRepo) SaveMonitorSubscription(_ context.Context, sub MonitorSubscription) error {
	r.saved = &sub
	return nil
}
func (r *subscriptionTestRepo) MonitorPriceSnapshot(context.Context, int64, int64) (MonitorPriceSnapshot, error) {
	price := r.price
	price.Hash = r.hash
	return price, nil
}

type subscriptionTestAccess struct{ groups []Group }

func (a *subscriptionTestAccess) GetAvailableGroups(context.Context, int64) ([]Group, error) {
	return a.groups, nil
}

type subscriptionTestUsers struct{ user *User }

func (u subscriptionTestUsers) GetByID(context.Context, int64) (*User, error) { return u.user, nil }

type subscriptionTestMonitor struct {
	ChannelMonitorV2Repository
	cfg *ChannelMonitorV2Config
}

func (r subscriptionTestMonitor) GetConfig(context.Context) (*ChannelMonitorV2Config, error) {
	return r.cfg, nil
}

type subscriptionTestMail struct {
	to, subject, body string
	err               error
}

func (m *subscriptionTestMail) SendEmail(_ context.Context, to, subject, body string) error {
	m.to, m.subject, m.body = to, subject, body
	return m.err
}

type subscriptionTestRuntime struct{}

func (subscriptionTestRuntime) GetFrontendURL(context.Context) string {
	return "https://site.example.test"
}

func (subscriptionTestRuntime) GetChannelMonitorRuntime(context.Context) ChannelMonitorRuntime {
	return ChannelMonitorRuntime{Enabled: true, Mode: "v4"}
}

func subscriptionServiceFixture() (*MonitorSubscriptionService, *subscriptionTestRepo, *subscriptionTestAccess, *subscriptionTestMail) {
	repo := &subscriptionTestRepo{hash: "baseline"}
	access := &subscriptionTestAccess{groups: []Group{{ID: 7, Name: "<script>group</script>", Status: StatusActive, Platform: PlatformOpenAI}}}
	mail := &subscriptionTestMail{}
	cfg := &ChannelMonitorV2Config{Enabled: true, Platforms: []ChannelMonitorV2PlatformConfig{{Platform: PlatformOpenAI, Enabled: true}}}
	return &MonitorSubscriptionService{repo: repo, access: access, users: subscriptionTestUsers{&User{ID: 3, Email: "viewer@example.test", Status: StatusActive}}, monitor: NewChannelMonitorV2Service(subscriptionTestMonitor{cfg: cfg}), mail: mail, now: time.Now, settings: subscriptionTestRuntime{}}, repo, access, mail
}

func TestMonitorSubscriptionOwnershipAndMailRecipient(t *testing.T) {
	svc, repo, access, mail := subscriptionServiceFixture()
	opts := MonitorSubscriptionOptions{Critical: true, Price: true, Locale: "zh"}
	_, err := svc.Save(context.Background(), 3, 99, opts)
	require.ErrorIs(t, err, ErrMonitorSubscriptionUnavailable)
	require.Nil(t, repo.saved)
	sub, err := svc.Save(context.Background(), 3, 7, opts)
	require.NoError(t, err)
	require.Equal(t, int64(3), sub.UserID)
	require.False(t, sub.Warning)
	require.Equal(t, "baseline", sub.State.PriceHash)
	err = svc.deliver(context.Background(), *sub, MonitorSubscriptionEvent{Kind: "critical", At: time.Now()})
	require.NoError(t, err)
	require.Equal(t, "viewer@example.test", mail.to)
	require.Contains(t, mail.body, "&lt;script&gt;")
	require.NotContains(t, mail.body, "<script>")
	mail.to = ""
	access.groups = nil
	require.NoError(t, svc.deliver(context.Background(), *sub, MonitorSubscriptionEvent{Kind: "price"}))
	require.Empty(t, mail.to)
}

func TestMonitorSubscriptionMailFailureIsRetryableAndEmptyOptionsRejected(t *testing.T) {
	svc, repo, _, mail := subscriptionServiceFixture()
	_, err := svc.Save(context.Background(), 3, 7, MonitorSubscriptionOptions{})
	require.Error(t, err)
	require.Nil(t, repo.saved)
	mail.err = errors.New("temporary SMTP failure")
	require.Error(t, svc.deliver(context.Background(), MonitorSubscription{UserID: 3, GroupID: 7, MonitorSubscriptionOptions: MonitorSubscriptionOptions{Price: true}}, MonitorSubscriptionEvent{Kind: "price"}))
}

type subscriptionTestRouter struct{ calls, releases int }

func (r *subscriptionTestRouter) route(context.Context, *Group, string, map[int64]struct{}) (*pelicanGroupRoute, error) {
	r.calls++
	return &pelicanGroupRoute{account: &Account{ID: 1}, model: "test-model", release: func() { r.releases++ }}, nil
}
func TestMonitorSubscriptionConfirmationExecutesOneRequestAndReleasesSlot(t *testing.T) {
	for _, status := range []string{"success", "failed"} {
		t.Run(status, func(t *testing.T) {
			svc, _, _, _ := subscriptionServiceFixture()
			router := &subscriptionTestRouter{}
			calls := 0
			svc.groups = &PelicanGroupTestService{router: router, runAccount: func(ctx context.Context, id int64, model string, cfg *PelicanTestConfig) (*ScheduledTestResult, error) {
				calls++
				require.Equal(t, ChannelMonitorV3ProbeQuestionKind, cfg.QuestionKind)
				require.Equal(t, 1, cfg.ParallelCount)
				return &ScheduledTestResult{Status: status, ResponseText: "2"}, nil
			}}
			failed, err := svc.confirm(context.Background(), &Group{ID: 7}, &ChannelMonitorV2Config{CandyProbes: []ChannelMonitorV2CandyProbe{{GroupID: 7, Enabled: true, Model: "test-model"}}}, ChannelMonitorV2Filter{})
			require.NoError(t, err)
			require.Equal(t, status == "failed", failed)
			require.Equal(t, 1, calls)
			require.Equal(t, 1, router.calls)
			require.Equal(t, 1, router.releases)
		})
	}
}

func TestMonitorSubscriptionGroupProcessingOnlyEnqueuesConfirmedFailures(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			svc, repo, _, _ := subscriptionServiceFixture()
			now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
			svc.now = func() time.Time { return now }
			cfg, _ := svc.monitor.GetConfig(context.Background())
			gid := int64(7)
			cells := []ChannelMonitorV2TrendPoint{}
			for _, minutes := range []int{-10, -5} {
				cells = append(cells, ChannelMonitorV2TrendPoint{BucketStart: now.Add(time.Duration(minutes) * time.Minute), Metrics: ChannelMonitorV2Metric{RequestCount: 50}, Health: ChannelMonitorV2Health{Overall: "critical", MinimumSample: 50}})
			}
			monitor := &channelMonitorV2RepoStub{config: *cfg, matrix: &ChannelMonitorV2Matrix{Coverage: ChannelMonitorV2Coverage{DataThrough: now}, Items: []ChannelMonitorV2MatrixRow{{GroupID: &gid, Buckets: cells}}}}
			svc.monitor = NewChannelMonitorV2Service(monitor)
			repo.current = MonitorSubscription{UserID: 3, GroupID: 7, SubscribedAt: now.Add(-time.Hour), MonitorSubscriptionOptions: MonitorSubscriptionOptions{Critical: true, Price: true}, State: MonitorSubscriptionState{PriceHash: "old"}}
			repo.confirmed = failed
			require.NoError(t, svc.processGroup(context.Background(), 7))
			require.Equal(t, 1, repo.probeCalls)
			require.Equal(t, "price", repo.events[0].Kind)
			if failed {
				require.Len(t, repo.events, 2)
				require.Equal(t, "critical", repo.events[1].Kind)
			} else {
				require.Len(t, repo.events, 1)
			}
			repo.events = nil
			require.NoError(t, svc.processGroup(context.Background(), 7))
			require.Empty(t, repo.events)
			require.Equal(t, 1, repo.probeCalls)
			now = now.Add(5 * time.Minute)
			monitor.matrix.Coverage.DataThrough = now
			monitor.matrix.Items[0].Buckets = append(cells, ChannelMonitorV2TrendPoint{BucketStart: now.Add(-5 * time.Minute), Metrics: ChannelMonitorV2Metric{RequestCount: 50}, Health: ChannelMonitorV2Health{Overall: "healthy", MinimumSample: 50}})
			require.NoError(t, svc.processGroup(context.Background(), 7))
			if failed {
				require.Len(t, repo.events, 1)
				require.Equal(t, "recovery", repo.events[0].Kind)
			} else {
				require.Empty(t, repo.events)
			}
		})
	}
}

type subscriptionDeletedUser struct{}

func (subscriptionDeletedUser) GetByID(context.Context, int64) (*User, error) {
	return nil, ErrUserNotFound
}
func TestMonitorSubscriptionSoftDeletedRecipientDoesNotBlockDelivery(t *testing.T) {
	svc, _, _, mail := subscriptionServiceFixture()
	svc.users = subscriptionDeletedUser{}
	require.NoError(t, svc.deliver(context.Background(), MonitorSubscription{UserID: 3, GroupID: 7}, MonitorSubscriptionEvent{Kind: "price"}))
	require.Empty(t, mail.to)
}

func TestMonitorSubscriptionPriceEventsKeepObservedRates(t *testing.T) {
	ctx := context.Background()
	svc, repo, access, mail := subscriptionServiceFixture()
	name := "Claude-kiro【企业正价*高缓】"
	access.groups[0].Name = name
	repo.price = MonitorPriceSnapshot{GroupName: name, Rates: MonitorPriceRates{Group: .36, Effective: .36}}
	sub, err := svc.Save(ctx, 3, 7, MonitorSubscriptionOptions{Price: true, Locale: "zh"})
	require.NoError(t, err)
	require.Equal(t, repo.price.Rates, *sub.State.PriceRates)
	repo.current = *sub
	cfg, _ := svc.monitor.GetConfig(ctx)
	svc.monitor = NewChannelMonitorV2Service(&channelMonitorV2RepoStub{config: *cfg})
	repo.hash, repo.price.Rates = "second", MonitorPriceRates{Group: .35, Effective: .35}
	require.NoError(t, svc.processGroup(ctx, 7))
	require.Len(t, repo.events, 1)
	first := repo.events[0]
	require.Equal(t, .36, first.PriceChange.Before.Group)
	require.Equal(t, .35, first.PriceChange.After.Group)
	require.NoError(t, svc.processGroup(ctx, 7))
	require.Len(t, repo.events, 1, "unchanged configuration must not notify again")
	repo.hash, repo.price.Rates = "third", MonitorPriceRates{Group: .34, Effective: .34}
	require.NoError(t, svc.processGroup(ctx, 7))
	require.Len(t, repo.events, 2)
	require.Equal(t, .35, repo.events[1].PriceChange.Before.Group)
	require.Equal(t, .36, first.PriceChange.Before.Group, "later observations cannot mutate queued events")
	access.groups[0].Name, access.groups[0].RateMultiplier = "later name", .34
	require.NoError(t, svc.deliver(ctx, repo.current, first))
	require.Contains(t, mail.body, "<h3>"+name+"</h3>")
	require.Contains(t, mail.body, "当前分组倍率：0.36→0.35")
	require.Contains(t, mail.body, `请及时关注渠道状态：<a href="https://site.example.test/monitor">当前站点</a>`)
	require.NotContains(t, mail.body, "0.34")
	require.Equal(t, "viewer@example.test", mail.to)
	firstBody := mail.body
	mail.err = errors.New("SMTP retry")
	require.Error(t, svc.deliver(ctx, repo.current, first))
	require.Equal(t, firstBody, mail.body)
}

func TestMonitorSubscriptionLegacyRatesAndNonRatePricing(t *testing.T) {
	svc, repo, _, _ := subscriptionServiceFixture()
	cfg, _ := svc.monitor.GetConfig(context.Background())
	svc.monitor = NewChannelMonitorV2Service(&channelMonitorV2RepoStub{config: *cfg})
	repo.current = MonitorSubscription{UserID: 3, GroupID: 7, MonitorSubscriptionOptions: MonitorSubscriptionOptions{Price: true}, State: MonitorSubscriptionState{PriceHash: "old"}}
	repo.price = MonitorPriceSnapshot{GroupName: "Fixture", Rates: MonitorPriceRates{Group: .35, Effective: .25}}
	require.NoError(t, svc.processGroup(context.Background(), 7))
	require.Len(t, repo.events, 1)
	require.Nil(t, repo.events[0].PriceChange.Before)
	body := monitorPriceEmailBody("Fixture", repo.events[0], "zh", "")
	require.Contains(t, body, "未记录→0.35")
	require.NotContains(t, body, "0→0.35")
	require.Contains(t, body, "本账号生效倍率：未记录→0.25")
	require.NotContains(t, body, "href=")
	repo.hash = "changed-channel-price"
	require.NoError(t, svc.processGroup(context.Background(), 7))
	body = monitorPriceEmailBody("Fixture", repo.events[1], "zh", "")
	require.Contains(t, body, "当前分组倍率：0.35（未变）")
	require.Contains(t, body, "其他定价配置已变动")
	repo.hash = "changed-user-rate"
	repo.price.Rates.Effective = 0
	require.NoError(t, svc.processGroup(context.Background(), 7))
	body = monitorPriceEmailBody("Fixture", repo.events[2], "en", "https://site.example.test")
	require.Contains(t, body, "Effective multiplier for your account: 0.25→0")
	require.Contains(t, body, "Current group multiplier: 0.35 (unchanged)")
	require.Contains(t, body, "Current site</a>")
}

func TestMonitorSubscriptionPriceMailSafetyAndLegacyOutbox(t *testing.T) {
	for _, tt := range []struct{ site, want string }{
		{"https://site.example.test/", "https://site.example.test/monitor"},
		{"https://site.example.test/sub6?token=discard#fragment", "https://site.example.test/sub6/monitor"},
		{"http://localhost:8080", "http://localhost:8080/monitor"},
		{"javascript:alert(1)", ""}, {"//site.example.test", ""}, {"https://user:secret@site.example.test", ""}, {"", ""},
	} {
		require.Equal(t, tt.want, monitorSubscriptionSiteURL(tt.site))
	}
	event := MonitorSubscriptionEvent{Kind: "price", At: time.Now(), PriceChange: &MonitorPriceChange{GroupName: `<img src=x onerror=alert(1)>`, Before: &MonitorPriceRates{}, After: MonitorPriceRates{Group: .35, Effective: .35}}}
	body := monitorPriceEmailBody("ignored", event, "zh", "https://site.example.test")
	require.Contains(t, body, "&lt;img")
	require.NotContains(t, body, "<img")
	require.Contains(t, body, "0→0.35", "zero is a real rate, not missing history")
	event.PriceChange = nil
	body = monitorPriceEmailBody("legacy", event, "zh", "https://site.example.test")
	require.Contains(t, body, "分组定价配置或本账号分组倍率已变动")
	require.False(t, strings.Contains(body, "→"), "old outbox events must not invent previous rates")
}
