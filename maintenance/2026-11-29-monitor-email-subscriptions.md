# Monitor group email subscriptions

This feature branch starts at public SUB6 main
`6b96c6e03df0692de41c6ca139c43ddfc278e290`. It imports no private ancestry and
merges no upstream changes. The base's recorded original-author adaptation is
Wei-Shaw/sub2api v0.2.25, commit `348997267d756eab5729bb6b78a275a15d18796a`;
existing upstream exclusions and provenance remain unchanged.

## Behavior

- Remove the user-facing V4 suffix and traffic/automatic-check explanation.
- Place an accessible bell before each group card's status badge, with light
  and dark theme colors. Unsaved subscriptions are grey; saved subscriptions
  are colored. Opening the dialog highlights the bell temporarily.
- Default to **critical/recovery and price** (options 2 and 3). Yellow is opt-in.
  Save starts a new subscription period; cancel discards edits; unsubscribe
  removes preferences and all undelivered mail for that account/group.
- Evaluate completed five-minute business sample cells using the existing
  monitor thresholds, once per new cell. Both adjacent cells must occur after
  saving and meet the configured minimum. Grey, missing, partial, pre-save and
  stale cells never form an alert pair. Changing the page's display range does
  not change alert intervals. For composite groups the worst sampled platform
  cell represents the group.
- Two yellow cells produce one warning per incident. Two red cells require
  an additional group request before an outage email. A successful test
  suppresses the outage; an actual failed/abnormal request confirms it. Only
  an episode previously queued as critical produces a green recovery email.
- Confirmation uses the group's configured monitor model, or its most-used
  recently observed model. It runs one scheduled account test, without account
  retries, with a 45-second timeout and the existing low-token monitor-probe
  mode. Missing models or scheduler errors leave the outage unconfirmed.
  All subscribers and replicas share the group/slot confirmation. Up to four
  groups are evaluated concurrently per background-worker process.
- Price alerts compare persisted fingerprints of group pricing fields, channel
  model/tier/time pricing and account-specific group multipliers. Renaming a
  group or changing its description does not alert. These are configuration
  changes, not notifications every time an existing time-of-day tariff starts.
  Checks run every minute; a change and reversion entirely between checks is
  not observable. Mail describes the change without disclosing pricing source
  records, account infrastructure, request contents or upstream errors.

## Authorization and delivery

JWT middleware supplies the account ID; request bodies cannot select an owner
or recipient. Subscription creation, evaluation and delivery require an active
account and current access to an enabled monitored group. SMTP always uses the
account's current primary email. User-controlled names are HTML-escaped.
Soft-deleted/inactive accounts and revoked groups cannot receive pending mail.
Deleting a subscription remains available when the monitor is turned off.

The background worker runs only on nodes configured for background jobs and
only while group statistics are active. Email delivery has an independent
five-second drain loop. PostgreSQL row/advisory locks coordinate replicas;
state updates and outbox inserts commit together. Delivery failure retains the
outbox event with exponential retry backoff up to one hour. Per-subscription
ordering preserves outage-before-recovery delivery. SMTP acceptance followed
by a crash before database acknowledgment can still redeliver; this is
at-least-once delivery, not a claim of exactly-once email.

## Migration and rollout

`345_monitor_email_subscriptions.sql` adds three isolated tables and indexes;
it does not rewrite existing business data or change billing. Existing users
are not subscribed automatically. It changes the migration fingerprint, so
the managed updater needs a separately reviewed/approved transition before
production adoption. The candidate distribution records the actual new schema fingerprint and
explicitly sets `rolling_compatible=false` with no online migration plan. The
controller's approved transitions remain unchanged; its eligibility test still
rejects this candidate as `migration_review_required`. This PR does not deploy.

Use the installation's existing SMTP configuration. A rollback can run the
previous application with these unused additive tables retained; preserve
the database and pending outbox before any later table removal. No production
database, service, DNS, firewall, balance or deployment was changed for this PR.

## Validation and publication review

The first CI distribution job rejected the stale baseline migration fingerprint.
The follow-up records the reviewed additive schema in build metadata and marks
these artifacts ineligible for automatic rolling upgrades. No migration check
is skipped and no controller transition is added. Metadata/controller regressions
verify the rejection. The initial failed CI remains visible for review.

The integration job also exposed an old-release fixture that included every
migration except 343/344 in its stable baseline. It now bounds the baseline at
prefix 342, retaining both same-prefix files and the original exact fingerprint.
The upgrade target still applies all current migrations and checks billing,
deduplication and rollback readers. The separate approved online-transition
fixture builds public base `6b96c6e03df0692de41c6ca139c43ddfc278e290`, whose schema
matches the controller's existing approval, and rejects any ledger entry above
344. It must not label this PR's 345 migration as an approved online transition.
Current-candidate fresh/repeat migrations and stable-binary rollback checks
continue to run against the complete candidate schema.
The corrected stable-to-current upgrade regression passed on disposable local
PostgreSQL, including the unchanged baseline fingerprint, blocked-DDL retry,
billing deduplication and repeated old-reader rollback checks. Local Redis only
served the harness ping; the CI job retains real Redis and race detection.

- Frontend ESLint, TypeScript checking and Vite production build passed.
- Full frontend suite: 595 files, 5,859 passed tests, 53 existing skips.
- Focused Go unit tests cover monitored paths plus new two-cell transitions,
  confirmation success/failure, recovery, freshness, ownership, recipient
  revocation, HTML escaping and retryable mail errors.
- Backend server builds on Windows. Linux/race/distribution checks remain
  subject to the exact PR SHA's CI; Windows builds are not Linux runtime proof.
- Dedicated disposable PostgreSQL: all migrations on an empty database and a
  second application of migration history passed. Tests exercise persisted
  preferences, foreign-owner deletion isolation, price fingerprint changes,
  eight concurrent confirmation claimants, eight concurrent mail workers,
  SMTP retry, transaction rollback and unsubscribe/edit queue cancellation.
  The PostgreSQL regression is included in CI with the `monitor_integration`
  build tag and requires an explicitly supplied disposable DSN.
- Headless browser checks with fictional local data: light/dark cards and
  dialogs, 390px width without horizontal overflow, default options 2/3,
  save and unsubscribe. SMTP and upstream production endpoints were not used.
- Base reachable history: 67 commits, 76 Gitleaks findings, all matching the
  existing exact-value/path/rule allowlist. The exported current tree also
  has 76 findings, all matching that allowlist after normalizing the export
  root in the private report. Final reachable history is rechecked before
  push. No new dependency or executable asset is
  introduced. CI still has read-only contents permission, uses only disposable
  test credentials and does not publish or deploy. Static scans do not prove
  the absence of malicious code or undiscovered secrets.

Recommendation: review and merge the feature after required CI passes. Treat
production rollout, SMTP delivery acceptance and managed migration approval as
separate work; no production-upgrade recommendation is implied by this PR.
