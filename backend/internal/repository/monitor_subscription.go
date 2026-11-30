package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.MonitorSubscriptionRepository = (*channelMonitorV2Repository)(nil)

const monitorSubscriptionColumns = `user_id, group_id, warning, critical, price, locale, subscribed_at, state`

type monitorSubscriptionScanner interface{ Scan(...any) error }

func scanMonitorSubscription(row monitorSubscriptionScanner) (s service.MonitorSubscription, err error) {
	var state []byte
	err = row.Scan(&s.UserID, &s.GroupID, &s.Warning, &s.Critical, &s.Price, &s.Locale, &s.SubscribedAt, &state)
	if err == nil {
		err = json.Unmarshal(state, &s.State)
	}
	return
}

func (r *channelMonitorV2Repository) ListMonitorSubscriptions(ctx context.Context, userID int64) ([]service.MonitorSubscription, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+monitorSubscriptionColumns+` FROM monitor_email_subscriptions WHERE user_id=$1 ORDER BY group_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []service.MonitorSubscription{}
	for rows.Next() {
		s, err := scanMonitorSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *channelMonitorV2Repository) SaveMonitorSubscription(ctx context.Context, s service.MonitorSubscription) error {
	state, err := json.Marshal(s.State)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO monitor_email_subscriptions (`+monitorSubscriptionColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (user_id,group_id) DO UPDATE SET warning=EXCLUDED.warning,critical=EXCLUDED.critical,price=EXCLUDED.price,locale=EXCLUDED.locale,subscribed_at=EXCLUDED.subscribed_at,state=EXCLUDED.state`, s.UserID, s.GroupID, s.Warning, s.Critical, s.Price, s.Locale, s.SubscribedAt, state)
	if err != nil {
		return err
	}
	// Editing preferences starts a new observation period, clearing old pending mail.
	if _, err = tx.ExecContext(ctx, `DELETE FROM monitor_email_outbox WHERE user_id=$1 AND group_id=$2`, s.UserID, s.GroupID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *channelMonitorV2Repository) DeleteMonitorSubscription(ctx context.Context, userID, groupID int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM monitor_email_subscriptions WHERE user_id=$1 AND group_id=$2`, userID, groupID)
	return err
}

func (r *channelMonitorV2Repository) MonitorSubscriptionGroups(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT group_id FROM monitor_email_subscriptions ORDER BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *channelMonitorV2Repository) ProcessMonitorSubscriptions(ctx context.Context, groupID int64, process func(*service.MonitorSubscription) ([]service.MonitorSubscriptionEvent, error)) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize replicas per group without blocking a busy group elsewhere.
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('monitor-subscriptions:' || $1::text,0))`, groupID).Scan(&locked); err != nil || !locked {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+monitorSubscriptionColumns+` FROM monitor_email_subscriptions WHERE group_id=$1 ORDER BY user_id FOR UPDATE`, groupID)
	if err != nil {
		return err
	}
	subs := []service.MonitorSubscription{}
	for rows.Next() {
		s, e := scanMonitorSubscription(rows)
		if e != nil {
			rows.Close()
			return e
		}
		subs = append(subs, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, sub := range subs {
		events, err := process(&sub)
		if err != nil {
			return err
		}
		state, err := json.Marshal(sub.State)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE monitor_email_subscriptions SET state=$3,subscribed_at=$4 WHERE user_id=$1 AND group_id=$2`, sub.UserID, groupID, state, sub.SubscribedAt); err != nil {
			return err
		}
		for _, event := range events {
			payload, err := json.Marshal(event.PriceChange)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO monitor_email_outbox(user_id,group_id,kind,occurred_at,price_change) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, sub.UserID, groupID, event.Kind, event.At, payload); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Only pricing-bearing fields enter the fingerprint; names, operational changes,
// row IDs and write timestamps do not send price alerts. No source JSON leaves
// the repository; only public group name and this subscriber's rates leave it.
func (r *channelMonitorV2Repository) MonitorPriceHash(ctx context.Context, userID, groupID int64) (string, error) {
	price, err := r.MonitorPriceSnapshot(ctx, userID, groupID)
	return price.Hash, err
}

// Fetch fingerprint and rates in one statement so concurrent edits cannot pair
// one configuration's fingerprint with another configuration's multiplier.
func (r *channelMonitorV2Repository) MonitorPriceSnapshot(ctx context.Context, userID, groupID int64) (service.MonitorPriceSnapshot, error) {
	var raw []byte
	var price service.MonitorPriceSnapshot
	err := r.db.QueryRowContext(ctx, `SELECT jsonb_build_object(
 'group', (SELECT jsonb_object_agg(key,value) FROM jsonb_each(to_jsonb(g)) WHERE key ~ '(price|pricing|rate_multiplier|rate_independent|billing|discount|peak_|free_openai_fast)'),
 'user_rate', (SELECT rate_multiplier FROM user_group_rate_multipliers WHERE user_id=$1 AND group_id=g.id),
 'channel', (SELECT jsonb_build_object('status',c.status,'billing_model_source',c.billing_model_source,
   'pricing',COALESCE((SELECT jsonb_agg(p.item ORDER BY p.item::text) FROM (
     SELECT (to_jsonb(mp)-ARRAY['id','channel_id','created_at','updated_at']) || jsonb_build_object('intervals',
       COALESCE((SELECT jsonb_agg(to_jsonb(i)-ARRAY['id','pricing_id','created_at','updated_at'] ORDER BY i.min_tokens,i.sort_order) FROM channel_pricing_intervals i WHERE i.pricing_id=mp.id),'[]'::jsonb)) AS item
     FROM channel_model_pricing mp WHERE mp.channel_id=c.id) p),'[]'::jsonb))
   FROM channel_groups cg JOIN channels c ON c.id=cg.channel_id WHERE cg.group_id=g.id)),
 g.name, g.rate_multiplier,
 COALESCE((SELECT rate_multiplier FROM user_group_rate_multipliers WHERE user_id=$1 AND group_id=g.id),g.rate_multiplier)
 FROM groups g WHERE g.id=$2 AND g.deleted_at IS NULL`, userID, groupID).Scan(&raw, &price.GroupName, &price.Rates.Group, &price.Rates.Effective)
	if err != nil {
		return price, err
	}
	price.Hash = fmt.Sprintf("%x", sha256.Sum256(raw))
	return price, nil
}

func (r *channelMonitorV2Repository) ConfirmMonitorFailure(ctx context.Context, groupID int64, slot time.Time, probe func() (bool, error)) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('monitor-confirmation:' || $1::text,0))`, groupID); err != nil {
		return false, err
	}
	var last time.Time
	var failed bool
	err = tx.QueryRowContext(ctx, `SELECT slot,failed FROM monitor_email_confirmations WHERE group_id=$1`, groupID).Scan(&last, &failed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil && !last.Before(slot) {
		return failed, nil
	}
	failed, err = probe()
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO monitor_email_confirmations(group_id,slot,failed) VALUES($1,$2,$3) ON CONFLICT(group_id) DO UPDATE SET slot=EXCLUDED.slot,failed=EXCLUDED.failed`, groupID, slot, failed); err != nil {
		return false, err
	}
	return failed, tx.Commit()
}

func (r *channelMonitorV2Repository) DeliverMonitorEmail(ctx context.Context, send func(context.Context, service.MonitorSubscription, service.MonitorSubscriptionEvent) error) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Lock the subscription first everywhere, including saves and unsubscribe.
	row := tx.QueryRowContext(ctx, `SELECT `+monitorSubscriptionColumns+` FROM monitor_email_subscriptions s
 WHERE EXISTS(SELECT 1 FROM monitor_email_outbox o WHERE o.user_id=s.user_id AND o.group_id=s.group_id AND o.retry_at<=now())
 ORDER BY (SELECT min(id) FROM monitor_email_outbox o WHERE o.user_id=s.user_id AND o.group_id=s.group_id)
 LIMIT 1 FOR UPDATE OF s SKIP LOCKED`)
	sub, err := scanMonitorSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var id int64
	var event service.MonitorSubscriptionEvent
	var payload []byte
	err = tx.QueryRowContext(ctx, `SELECT id,kind,occurred_at,price_change FROM monitor_email_outbox WHERE user_id=$1 AND group_id=$2 ORDER BY id LIMIT 1 FOR UPDATE`, sub.UserID, sub.GroupID).Scan(&id, &event.Kind, &event.At, &payload)
	if err != nil {
		return false, err
	}
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &event.PriceChange); err != nil {
			return false, err
		}
	}
	sendCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	deliveryErr := send(sendCtx, sub, event)
	cancel()
	if deliveryErr != nil {
		// Preserve chronological order and back off the whole recipient/group queue.
		_, err = tx.ExecContext(ctx, `UPDATE monitor_email_outbox SET attempts=attempts+1,retry_at=now()+make_interval(secs=>LEAST(3600,60*power(2,LEAST(attempts,6))::int)) WHERE user_id=$1 AND group_id=$2`, sub.UserID, sub.GroupID)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM monitor_email_outbox WHERE id=$1`, id)
	}
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, deliveryErr
}
