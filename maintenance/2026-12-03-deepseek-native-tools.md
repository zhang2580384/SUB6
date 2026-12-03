# Native DeepSeek HTTP tools

## Provenance and scope

- SUB6 base: `0ce355c99c253566f86a3abaa34855cb55ff7405`.
- Original-author source inspected: `Wei-Shaw/sub2api` main at
  `f4b6acf2f9866a4ca1e7811100e86dea71d3281d`. No native implementation of these
  five routes was present. No upstream commits are merged by this change.
- A separately configured API provider was verified with authorized synthetic
  requests before implementation. All five endpoints returned valid results.
  The deployed gateway returned 404 for the same five authenticated routes.
  Credentials, provider identity, exports and response bodies remain outside
  public source control. Source-project support and API-provider support are
  separate findings.
- This change prepares a public PR only. No production deployment, configuration,
  database, balance, DNS or firewall changes are included.

## Behavior

DeepSeek API-key accounts in DeepSeek groups support these HTTP POST routes:

| Endpoint | Implicit model | Native request | Billing unit |
| --- | --- | --- | --- |
| `/v1/tools/search` | `deepseek-search` | JSON `query` | Nonempty successful result |
| `/v1/tools/fetch` | `deepseek-fetch` | JSON `url` | Nonempty successful content |
| `/v1/tools/tts` | `deepseek-tts` | JSON `text` | Chinese character = 2, other code point = 1 |
| `/v1/tools/asr` | `deepseek-asr` | Multipart `file` | `duration_ms` rounded up to seconds |
| `/v1/tools/ocr` | `deepseek-ocr` | Multipart `file`, `purpose` | Successful `page_count` |

The endpoint supplies the model for allowlists, user-denied models, queue
permission revalidation and scheduling. No model is injected into upstream
JSON or multipart data. Conflicting model fields and duplicate JSON fields are
rejected. Account model allowlists still apply. Tool models cannot select chat
capabilities. Chat alias rewriting does not change native tool identity or price.

Requests retain existing authentication, user/key/account concurrency, RPM,
moderation, billing eligibility, inflight balance reservation and mandatory
usage recording. New durable money-event IDs prevent a reused client request ID
from collapsing separate successful calls. Token usage returned by OCR is never
used for charging. No database migration is necessary.

Search `query`/`ori_question` and TTS `text` are normalized only for the shared
prompt and legacy moderation pipeline, while the original upstream request stays
unchanged. Each fixed route is registered in the prompt-audit coverage manifest.
Fetch, ASR and OCR have explicit no-generation-prompt classifications; binary
uploads never enter prompt snapshot storage.

The configured provider origin, bearer credential and account proxy are used;
redirects are disabled. Fetch URLs are sent to the provider; SUB6 never fetches
the caller's URL itself. Explicit 404/405/501 responses may switch to another
eligible account within the existing switch limit. Permission errors, other
provider errors, HTTP-200 error objects, interrupted streams and ambiguous
transport failures are not retried. Tool denials do not disable chat accounts.
Provider error details are replaced with a generic error to avoid disclosing
credentials or internal infrastructure.

TTS streams audio and validates WAV framing or PCM alignment; upstream read
failures are not billed as successful audio.
TTS clients can check the `X-Sub6-Audio-Status` HTTP trailer (`complete` or
`incomplete`), including failures after the HTTP status was already committed.
OCR forwards leading whitespace
keepalives and validates the final bounded JSON object. After a client
disconnect, bounded upstream work is drained for accounting, subject to the
existing admission lease. A failed recognition is not billed.

## Prices and limits

Defaults verified on 2026-12-03: search/fetch $0.75 per 1,000 successful calls,
TTS $0.225 per 10,000 weighted characters, ASR $0.058 per hour, and OCR $0.225
per 1,000 successfully recognized pages. TTS/ASR defaults reflect the provider's
published limited-time 50% price and require review when that promotion changes.
Explicit group/channel **per-request** pricing replaces the price of the whole
successful call (including a configured zero price and its base request tier); it is not multiplied by
characters, seconds or pages. The existing base user/group/account multiplier
applies. Chat token prices and chat peak multipliers are not applied at settlement.

Request limits are enforced before middleware buffers the body: JSON 64 KiB,
ASR file 8 MiB, OCR file 100 MiB, plus at most 64 KiB multipart envelope.
Smaller configured text/general request limits and the shared body-memory budget
still apply. ASR reserves up to 120 seconds and OCR up to 1,000 pages; these
conservative reservations can reject a low-balance request even when the final
file would cost less. Settlement uses actual returned quantities. Responses
respect the configured upstream response cap, audio is separately bounded, and
one upstream execution has a four-minute ceiling.

This PR does not implement TTS WebSocket mode, Composite groups, new chat tool
translation, automatic tool capability probes, or a new pricing UI. Native
quantities determine cost but are not stored as invented token counts. Existing
usage rows show the tool model, endpoint and cost. Account-statistics token-price
overrides do not reinterpret native tool quantities.

## Verification and rollout

Focused tests cover all five native payloads, binary fidelity, implicit-model
admission, request limits, capability boundaries, duration rounding, weighted
characters, empty results, OCR embedded errors, finite/streaming WAV responses,
partial audio failures, no replay, per-request price overrides and billing ID
precedence. Local opt-in live verification uses synthetic content only; its
test harness and private credentials are excluded from publication.

Initial direct provider probes succeeded for all five endpoints. The later local
adapter live run succeeded for search, fetch, ASR and OCR, while a TTS response
ended early after returning audio. An independent direct Python request also
raised `IncompleteRead`. This is evidence of intermittent provider stream
failure, not lack of TTS capability. It must not be described as a clean live
TTS acceptance. Unit fixtures cover complete audio and interrupted responses;
partial upstream audio is not replayed or settled as a successful call.

Full repository CI must pass on the PR's final SHA before merge. No schema
changes are required. A subsequent separately authorized rollout can deploy the
reviewed build; rollback restores the previous application image. Until then,
the running gateway retains its existing behavior.

## Primary protocol references

- https://api-docs.deepseek.com/guides/search/
- https://api-docs.deepseek.com/guides/tts/
- https://api-docs.deepseek.com/guides/asr/
- https://api-docs.deepseek.com/guides/ocr/
- https://api-docs.deepseek.com/api/search/
- https://api-docs.deepseek.com/api/fetch/
- https://api-docs.deepseek.com/api/tts/
- https://api-docs.deepseek.com/api/asr/
- https://api-docs.deepseek.com/api/ocr/
