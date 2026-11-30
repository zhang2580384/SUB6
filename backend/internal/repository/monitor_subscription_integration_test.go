//go:build monitor_integration

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// This focused harness needs only a disposable PostgreSQL database, not Redis.
// The dedicated tag fails rather than silently skipping when its DSN is absent.
func TestMonitorSubscriptionPostgres(t *testing.T) {
	dsn := os.Getenv("SUB6_MONITOR_TEST_POSTGRES_DSN")
	require.NotEmpty(t, dsn, "set a disposable PostgreSQL DSN")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, ApplyMigrations(ctx, db))
	// Reapplying confirms migration checksum/idempotency behavior on an upgraded database.
	require.NoError(t, ApplyMigrations(ctx, db))
	repo := &channelMonitorV2Repository{db: db}
	stamp := time.Now().UnixNano()
	var uid, other, gid, cid, pid int64
	require.NoError(t, db.QueryRow(`INSERT INTO users(email,password_hash) VALUES($1,'fixture-only') RETURNING id`, fmt.Sprintf("monitor-%d@example.test", stamp)).Scan(&uid))
	require.NoError(t, db.QueryRow(`INSERT INTO users(email,password_hash) VALUES($1,'fixture-only') RETURNING id`, fmt.Sprintf("other-%d@example.test", stamp)).Scan(&other))
	require.NoError(t, db.QueryRow(`INSERT INTO groups(name,platform) VALUES($1,'openai') RETURNING id`, fmt.Sprintf("monitor-%d", stamp)).Scan(&gid))
	defer db.Exec(`DELETE FROM users WHERE id IN ($1,$2)`, uid, other)
	defer db.Exec(`DELETE FROM groups WHERE id=$1`, gid)
	require.NoError(t, db.QueryRow(`INSERT INTO channels(name) VALUES($1) RETURNING id`, fmt.Sprintf("monitor-channel-%d", stamp)).Scan(&cid))
	defer db.Exec(`DELETE FROM channels WHERE id=$1`, cid)
	_, err = db.Exec(`INSERT INTO channel_groups(channel_id,group_id) VALUES($1,$2)`, cid, gid)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`INSERT INTO channel_model_pricing(channel_id,platform,models,input_price) VALUES($1,'openai','["test-model"]',0.000001) RETURNING id`, cid).Scan(&pid))
	now := time.Now().UTC().Truncate(time.Microsecond)
	hash, err := repo.MonitorPriceHash(ctx, uid, gid)
	require.NoError(t, err)
	sub := service.MonitorSubscription{UserID: uid, GroupID: gid, SubscribedAt: now, MonitorSubscriptionOptions: service.MonitorSubscriptionOptions{Critical: true, Price: true, Locale: "zh"}, State: service.MonitorSubscriptionState{PriceHash: hash}}
	require.NoError(t, repo.SaveMonitorSubscription(ctx, sub))
	own, err := repo.ListMonitorSubscriptions(ctx, uid)
	require.NoError(t, err)
	require.Len(t, own, 1)
	require.Equal(t, hash, own[0].State.PriceHash)
	otherSubs, err := repo.ListMonitorSubscriptions(ctx, other)
	require.NoError(t, err)
	require.Empty(t, otherSubs)
	require.NoError(t, repo.DeleteMonitorSubscription(ctx, other, gid))
	own, err = repo.ListMonitorSubscriptions(ctx, uid)
	require.NoError(t, err)
	require.Len(t, own, 1)

	t.Run("price fingerprint ignores labels and tracks actual price configuration", func(t *testing.T) {
		_, err := db.Exec(`UPDATE groups SET description='renamed fixture',updated_at=now() WHERE id=$1`, gid)
		require.NoError(t, err)
		unchanged, err := repo.MonitorPriceHash(ctx, uid, gid)
		require.NoError(t, err)
		require.Equal(t, hash, unchanged)
		_, err = db.Exec(`UPDATE channel_model_pricing SET input_price=0.000002 WHERE id=$1`, pid)
		require.NoError(t, err)
		changed, err := repo.MonitorPriceHash(ctx, uid, gid)
		require.NoError(t, err)
		require.NotEqual(t, hash, changed)
		_, err = db.Exec(`INSERT INTO channel_pricing_intervals(pricing_id,input_price,min_tokens) VALUES($1,0.000003,1000)`, pid)
		require.NoError(t, err)
		tier, err := repo.MonitorPriceHash(ctx, uid, gid)
		require.NoError(t, err)
		require.NotEqual(t, changed, tier)
		_, err = db.Exec(`INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,0.5)`, uid, gid)
		require.NoError(t, err)
		userRate, err := repo.MonitorPriceHash(ctx, uid, gid)
		require.NoError(t, err)
		require.NotEqual(t, tier, userRate)
	})

	t.Run("replicas share one real confirmation", func(t *testing.T) {
		var calls atomic.Int32
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				failed, e := repo.ConfirmMonitorFailure(ctx, gid, now, func() (bool, error) { calls.Add(1); return true, nil })
				if e == nil && !failed {
					e = errors.New("missing confirmation")
				}
				errs[i] = e
			}(i)
		}
		wg.Wait()
		for _, e := range errs {
			require.NoError(t, e)
		}
		require.Equal(t, int32(1), calls.Load())
	})

	event := service.MonitorSubscriptionEvent{Kind: "critical", At: now}
	enqueue := func(s *service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error) {
		s.State.Alert = "critical"
		return []service.MonitorSubscriptionEvent{event}, nil
	}
	require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, enqueue))
	require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, enqueue))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM monitor_email_outbox WHERE user_id=$1`, uid).Scan(&count))
	require.Equal(t, 1, count)
	t.Run("SMTP failure retains event and retries without duplicate consumption", func(t *testing.T) {
		found, err := repo.DeliverMonitorEmail(ctx, func(context.Context, service.MonitorSubscription, service.MonitorSubscriptionEvent) error {
			return errors.New("temporary SMTP failure")
		})
		require.True(t, found)
		require.Error(t, err)
		var attempts int
		var retry time.Time
		require.NoError(t, db.QueryRow(`SELECT attempts,retry_at FROM monitor_email_outbox WHERE user_id=$1`, uid).Scan(&attempts, &retry))
		require.Equal(t, 1, attempts)
		require.True(t, retry.After(now))
		_, err = db.Exec(`UPDATE monitor_email_outbox SET retry_at=now() WHERE user_id=$1`, uid)
		require.NoError(t, err)
		var delivered atomic.Int32
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, errs[i] = repo.DeliverMonitorEmail(ctx, func(_ context.Context, s service.MonitorSubscription, e service.MonitorSubscriptionEvent) error {
					if s.UserID != uid || e.Kind != "critical" {
						return errors.New("incorrect recipient/event")
					}
					delivered.Add(1)
					return nil
				})
			}(i)
		}
		wg.Wait()
		for _, e := range errs {
			require.NoError(t, e)
		}
		require.Equal(t, int32(1), delivered.Load())
	})
	t.Run("state and event rollback together", func(t *testing.T) {
		require.Error(t, repo.ProcessMonitorSubscriptions(ctx, gid, func(s *service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error) {
			s.State.Alert = "warning"
			return nil, errors.New("rollback")
		}))
		own, err := repo.ListMonitorSubscriptions(ctx, uid)
		require.NoError(t, err)
		require.Equal(t, "critical", own[0].State.Alert)
	})
	t.Run("editing and unsubscribing clear queued mail", func(t *testing.T) {
		require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, enqueue))
		require.NoError(t, repo.SaveMonitorSubscription(ctx, sub))
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM monitor_email_outbox WHERE user_id=$1`, uid).Scan(&count))
		require.Zero(t, count)
		require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, enqueue))
		require.NoError(t, repo.DeleteMonitorSubscription(ctx, uid, gid))
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM monitor_email_outbox WHERE user_id=$1`, uid).Scan(&count))
		require.Zero(t, count)
	})
	t.Run("price snapshots survive later edits and SMTP retry", func(t *testing.T) {
		_, err := db.Exec(`UPDATE groups SET rate_multiplier=0.36 WHERE id=$1`, gid)
		require.NoError(t, err)
		before, err := repo.MonitorPriceSnapshot(ctx, uid, gid)
		require.NoError(t, err)
		require.Equal(t, .36, before.Rates.Group)
		require.Equal(t, .5, before.Rates.Effective, "user override replaces group rate")
		public, err := repo.MonitorPriceSnapshot(ctx, other, gid)
		require.NoError(t, err)
		require.Equal(t, .36, public.Rates.Effective, "another user does not inherit this override")
		sub.State = service.MonitorSubscriptionState{PriceHash: before.Hash, PriceRates: &before.Rates}
		require.NoError(t, repo.SaveMonitorSubscription(ctx, sub))
		_, err = db.Exec(`UPDATE groups SET rate_multiplier=0.35 WHERE id=$1`, gid)
		require.NoError(t, err)
		after, err := repo.MonitorPriceSnapshot(ctx, uid, gid)
		require.NoError(t, err)
		require.NotEqual(t, before.Hash, after.Hash)
		priceEvent := service.MonitorSubscriptionEvent{Kind: "price", At: now, PriceChange: &service.MonitorPriceChange{GroupName: after.GroupName, Before: &before.Rates, After: after.Rates}}
		require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, func(s *service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error) {
			s.State.PriceHash, s.State.PriceRates = after.Hash, &after.Rates
			return []service.MonitorSubscriptionEvent{priceEvent}, nil
		}))
		// A second event arrives before the first mail is delivered.
		_, err = db.Exec(`UPDATE groups SET rate_multiplier=0.34 WHERE id=$1`, gid)
		require.NoError(t, err)
		latest, err := repo.MonitorPriceSnapshot(ctx, uid, gid)
		require.NoError(t, err)
		nextEvent := service.MonitorSubscriptionEvent{Kind: "price", At: now.Add(time.Minute), PriceChange: &service.MonitorPriceChange{GroupName: latest.GroupName, Before: &after.Rates, After: latest.Rates}}
		require.NoError(t, repo.ProcessMonitorSubscriptions(ctx, gid, func(s *service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error) {
			s.State.PriceHash, s.State.PriceRates = latest.Hash, &latest.Rates
			return []service.MonitorSubscriptionEvent{nextEvent}, nil
		}))
		freshRepo := &channelMonitorV2Repository{db: db}
		found, err := freshRepo.DeliverMonitorEmail(ctx, func(_ context.Context, s service.MonitorSubscription, e service.MonitorSubscriptionEvent) error {
			require.Equal(t, latest.Rates, *s.State.PriceRates)
			require.Equal(t, priceEvent.PriceChange, e.PriceChange)
			return errors.New("retry fixture")
		})
		require.True(t, found)
		require.Error(t, err)
		_, err = db.Exec(`UPDATE monitor_email_outbox SET retry_at=now() WHERE user_id=$1`, uid)
		require.NoError(t, err)
		for _, expected := range []service.MonitorSubscriptionEvent{priceEvent, nextEvent} {
			found, err := freshRepo.DeliverMonitorEmail(ctx, func(_ context.Context, _ service.MonitorSubscription, e service.MonitorSubscriptionEvent) error {
				require.Equal(t, expected.PriceChange, e.PriceChange)
				return nil
			})
			require.True(t, found)
			require.NoError(t, err)
		}
		// A payload encode failure must roll back both baseline and outbox.
		require.Error(t, repo.ProcessMonitorSubscriptions(ctx, gid, func(s *service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error) {
			s.State.PriceHash = "must-roll-back"
			return []service.MonitorSubscriptionEvent{{Kind: "price", At: now, PriceChange: &service.MonitorPriceChange{After: service.MonitorPriceRates{Group: math.NaN()}}}}, nil
		}))
		own, err := repo.ListMonitorSubscriptions(ctx, uid)
		require.NoError(t, err)
		require.Equal(t, latest.Hash, own[0].State.PriceHash)
		// Pre-upgrade outbox rows have NULL payload and remain consumable.
		_, err = db.Exec(`INSERT INTO monitor_email_outbox(user_id,group_id,kind,occurred_at) VALUES($1,$2,'price',$3)`, uid, gid, now)
		require.NoError(t, err)
		found, err = freshRepo.DeliverMonitorEmail(ctx, func(_ context.Context, _ service.MonitorSubscription, e service.MonitorSubscriptionEvent) error {
			require.Nil(t, e.PriceChange)
			return nil
		})
		require.True(t, found)
		require.NoError(t, err)
		require.NoError(t, repo.DeleteMonitorSubscription(ctx, uid, gid))
	})
}
