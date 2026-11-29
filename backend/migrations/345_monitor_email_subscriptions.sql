-- Opt-in, account-owned monitor notifications. No existing data is rewritten.
SET LOCAL lock_timeout = '5s';
CREATE TABLE monitor_email_subscriptions (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    warning BOOLEAN NOT NULL DEFAULT FALSE,
    critical BOOLEAN NOT NULL DEFAULT TRUE,
    price BOOLEAN NOT NULL DEFAULT TRUE,
    locale TEXT NOT NULL DEFAULT 'zh' CHECK (locale IN ('zh', 'en')),
    subscribed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    state JSONB NOT NULL DEFAULT '{}',
    PRIMARY KEY (user_id, group_id),
    CHECK (warning OR critical OR price)
);
CREATE INDEX monitor_email_subscriptions_group ON monitor_email_subscriptions(group_id);
CREATE TABLE monitor_email_confirmations (
    group_id BIGINT PRIMARY KEY REFERENCES groups(id) ON DELETE CASCADE,
    slot TIMESTAMPTZ NOT NULL,
    failed BOOLEAN NOT NULL
);
CREATE TABLE monitor_email_outbox (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('warning', 'critical', 'recovery', 'price')),
    occurred_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    retry_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    FOREIGN KEY (user_id, group_id) REFERENCES monitor_email_subscriptions(user_id, group_id) ON DELETE CASCADE,
    UNIQUE (user_id, group_id, kind, occurred_at)
);
CREATE INDEX monitor_email_outbox_due ON monitor_email_outbox(retry_at, id);
