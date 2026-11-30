# Monitor price-change email details

Based on public SUB6 main `b8660d9eefc988479d3e500c62627d51e4a46bd8`.
No upstream merge, private ancestry, live account changes or deployment.

## Behavior

The group bell's price subscription now reports observed old/new group rates:

> Claude-kiro【企业正价*高缓】
>
> 当前分组倍率：0.36→0.35
>
> 请及时关注渠道状态：当前站点

The site link uses the configured frontend URL plus `/monitor`. It supports
deployment path prefixes, accepts only HTTP(S) URLs without embedded credentials,
and strips query/fragment data. A missing/invalid URL produces a plain instruction
to sign in to the current site. Group names and HTML attributes are escaped.
English subscribers receive English text. Notification options remain unchanged.

Saving a subscription captures the group's rate and the current user's effective
rate (a user override replaces the group rate). If a user override applies, mail
also shows the account's effective rate. A change in channel/model/tier pricing
still notifies but explicitly marks unchanged multipliers rather than inventing
a multiplier change. Existing subscriptions are backfilled on their next normal
observation; if a change is detected before a baseline exists, mail says the old
rate was not recorded. Legacy queued events retain the generic price notice.

Fingerprint, group name and rates come from one database statement. Each event
persists its own old/new rate snapshot, atomically with subscription state, so
later edits and SMTP retries cannot replace an earlier event's values. Delivery
still checks current access and sends only to the subscribing account's current
email address. Only that account's override is read. SMTP remains at-least-once.
The existing one-minute polling cadence is unchanged: intermediate changes that
occur and revert between observations cannot be reported.

## Migration and rollback

`346_monitor_price_change_details.sql` adds a nullable JSONB `price_change` column
to the outbox, with a bounded lock timeout and no business-data rewrite. Existing
rows remain readable. Rate baselines extend the existing JSONB subscription state.
Apply migrations before running the new binary. This DDL still needs a brief
table lock; a timeout must be retried after the blocking transaction finishes.

The distribution fingerprint is updated to the actual candidate schema.
`rolling_compatible=false` and the empty online migration plan are retained;
no controller-approved transition is added. Automatic production upgrade remains
blocked pending separate review. Roll back the application with the added column
retained; old binaries send generic price mail and may drop the new JSON state
fields on subsequent updates. Re-upgrade may therefore need to establish a fresh
baseline. Preserve pending notifications before any future column removal.

## Verification

Focused service regressions cover old/new rates, multiple changes before delivery,
retry stability, legacy baselines/outbox, zero multipliers, effective user rates,
unrelated pricing edits, localized content, escaped names and validated site links.
The PostgreSQL regression checks persisted snapshots using a fresh repository
instance, independent successive events, SMTP retry, rollback on invalid payload,
and delivery of pre-migration NULL payloads. Existing ownership, duplicate delivery,
edit/unsubscribe and confirmation tests remain in place. Full CI and artifact
validation must complete for the exact PR head before release consideration.

Local results: 20 focused service leaf cases passed; the PostgreSQL suite passed
both on an existing fixture database and a fresh database, including full/repeat
migrations. Three distribution-contract tests and 23 controller tests passed
(two platform-specific skips on Windows). Linux and race checks run in CI.
