# VBSec Round-2 Fixes Implementation Plan

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30
**Research ref**: [`vbsec-reports/scan-2026-11-30-195845.md`](../../vbsec-reports/scan-2026-11-30-195845.md)
**Ngày tạo**: 2026-11-30
**Trạng thái**: Draft

> **For agentic workers:** implement task-by-task in order. Steps use checkbox (`- [ ]`) syntax. Test first (failing), implement, re-test, commit per step.

**Goal:** Close all 40 residual findings (0 CRITICAL, 7 HIGH, 14 MEDIUM, 19 LOW) from re-scan scan-2026-11-30-195845 — bring verdict from WARN to PASS.

**Architecture:** Same approach as round 1 — targeted patches at reported `file:line`, reuse existing helpers (`revokeCredentials`, `emailSendLimiter`, `hostBusy`, `canManageEventType`, `netutil`, `wrapUntrusted`, rate limiters). One new migration (00084) for the stripe checkout price snapshot + sweeping legacy `sms_twilio_token`. No new dependencies.

**Tech Stack:** Go (handler/booking/mailer/caldav/livekit/server), SQLite migration, `go test`.

**Finding IDs:** H1..H7 = HIGH section, M1..M14 = MEDIUM, L1..L19 = LOW của report.

## Global Constraints

- AGENTS.md rules: UTC, parameterized SQL, `MaxBytesReader`, fail-closed, one commit per task.
- Test-first: write failing regression test before the fix.
- Do NOT re-break round-1 fixes (re-scan confirmed they hold — keep tests that assert them).
- Subagent wave layout (file-disjoint) suggested per task group; parent reviews + commits.

## Review Focus

- **Identity binding (H1, H2)** — the fix must not break legitimate first-time linking for calendar/zoom connect or SSO; test the happy path end-to-end, not just the rejection.
- **Booking lifecycle guards (H4, M3, M4, L1)** — `end_at <= now` uses UTC `time.Now()`; test boundary exactly at end_at and with `approval_state` variants (pending/declined/expired/approved/none).
- **Troubleshooter (H5, M1)** — the new per-host disclosure rule must still let an owner debug their own event; define the allowed viewer set explicitly (self / admin / delegated) and test watcher, assigned-host, owner, admin, and the add-victim-as-host attack.
- **Stripe (M6, M7, L9)** — snapshot writes must be idempotent for in-flight checkouts created before the migration (fall back to current ET price only for legacy rows, documented).
- **Slots clamp (H6)** — clamping `from` must not break legit past-date slots requests clients may rely on (decide: silently clamp vs 400; recommend clamp to today silently, cap range width).

---

### Task 1: Microsoft login — bind to verified identity, not mutable `mail` (fixes H1 — BROKEN-ACCESS-CONTROL)

**Files:**
- Modify: `internal/handler/auth_microsoft.go` (~:100-130), `internal/handler/auth_oauth.go` (~:40-70)

- [ ] **Step 1 — failing test** `auth_microsoft_test.go`: Graph `/me` returns `mail` = existing victim's local email but an `id`/tenant the victim never linked → login must NOT create the victim's session (401/403 or unlinked-account error).
- [ ] **Step 2** — run `go test ./internal/handler -run TestMicrosoft` → FAIL.
- [ ] **Step 3** — implement: use Graph `id` + `tid` as the link key (store/compare against a `microsoft_oid`/`tid` column if the schema has one, else add to the OAuth link table — check `oauthstore`); only fall back to email-match when the email is independently verified (Graph `mail` non-empty AND mailbox provisioned — prefer `userPrincipalName` domain + verified_domains check, or require the account to have been invited/linked while signed in). Enforce configured tenant allowlist. Keep `#EXT#` rejection.
- [ ] **Step 4** — test PASS; existing Microsoft-login tests still green.
- [ ] **Step 5** — commit `fix(security): bind microsoft login to immutable tenant/object identity`

### Task 2: OAuth connect — close the session-binding bypass (fixes H2 — CSRF + L? calendar callback limiter)

**Files:**
- Modify: `internal/handler/oauth_state.go` (:100-130), `internal/handler/calendar.go`, `internal/handler/zoom_connect.go`, `internal/server/server.go` (:588)

- [ ] **Step 1 — failing test** `oauth_state_test.go`: (a) state created with empty `SessionID` (API-key initiation) → callback with a different valid session is REJECTED; (b) cookie-initiated state → callback with no session cookie is REJECTED; (c) happy path same-session still works.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: for API-key-initiated connects, require a browser-bound connect cookie at initiation — mint an opaque `oauth_link` cookie (HMAC(nonce + userID)) on connect even for API-key callers (the connect URL is opened in a browser anyway); `checkOAuthSession` requires: recorded SessionID == caller session OR recorded cookie nonce == presented cookie. Empty-SessionID state + no valid connect cookie → reject. Treat state as bound, never bearer.
- [ ] **Step 4** — while in server.go: mount the same `RateLimit(30, time.Minute)` on `GET /v1/calendar/callback` (parity with zoom).
- [ ] **Step 5** — test PASS incl. round-1 state tests still green.
- [ ] **Step 6** — commit `fix(security): bind oauth connect to browser cookie even for api-key initiation`

### Task 3: Revoke API keys on credential compromise + reauth-to-mint (fixes H3 — AUTH-SESSION-LIFECYCLE)

**Files:**
- Modify: `internal/handler/session.go` (:40-60, :160-180), `internal/handler/apikey.go` (:52-98), `internal/handler/password_reset.go`, `internal/handler/email_auth.go`, `cmd/calnode/reset_admin.go`

- [ ] **Step 1 — failing test** `password_reset_test.go`/`session_test.go`: create API key → reset password (any path) → API key rejected by `RequireAuth`; sign-out-all → same.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: extend `revokeCredentials` to also `DELETE FROM api_keys WHERE user_id = ?` in the same transaction (reset, change-password, admin-set, CLI reset, revoke-all). In `CreateAPIKey` (apikey.go), require `current_password` for password-accounts and verify it before minting (OAuth-only users: require a recent-session marker or admin — pick simplest consistent rule, document in code).
- [ ] **Step 4** — test PASS.
- [ ] **Step 5** — commit `fix(security): revoke api keys on credential recovery and require reauth to mint`

### Task 4: Booking lifecycle guards — ended/declined bookings (fixes H4, M3, M4, L1)

**Files:**
- Modify: `internal/booking/service.go` (Cancel ~:300-360, CancelByToken ~:690, Reschedule ~:540-620, SetApproval ~:815, Claim ~:886)
- Modify: `internal/handler/booking_handler.go`, `internal/handler/manage_handler.go`, `internal/handler/reschedule_handler.go` (error mapping if needed)

- [ ] **Step 1 — failing tests** `internal/booking/service_test.go` (new cases in cancel/reschedule/claim/approval test files):
  - `CancelByToken`/`Cancel` on booking with `end_at` past → `ErrBookingEnded`, no refund call.
  - `Reschedule` on past booking → `ErrBookingEnded`; on `approval_state='declined'`/`'expired'` → error.
  - `Claim` on `approval_state` pending/declined → rejected; claimant busy at that time → rejected.
  - `SetApproval` by a watcher who claimed (non-primary seat) → still rejected (approval requires event-type host authority).
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: `Cancel`/`CancelByID`/`CancelByToken` reject `end_at <= now` (keep `ErrAlreadyCancelled` semantics). `Reschedule` rejects past `end_at` + `approval_state IN ('declined','expired')`. `Claim` requires `approval_state IN ('none','approved')` + runs `hostBusy` for claimant + rejects `end_at <= now` (already). `SetApproval`: gate on `event_type_hosts` membership for that ET (or primary seat), not merely any `booking_hosts` row — check how `seated` is computed and tighten to event-type hosts OR primary host.
- [ ] **Step 4** — verify no refund path fires for past bookings (check `refundBookingPayment` gate too as belt-and-suspenders: skip when `end_at` past).
- [ ] **Step 5** — tests PASS; `go test ./internal/booking ./internal/handler` green.
- [ ] **Step 6** — commit `fix(security): guard cancel/reschedule/claim/approve on booking lifecycle state`

### Task 5: Troubleshooter — per-host disclosure authorization (fixes H5, M1)

**Files:**
- Modify: `internal/handler/troubleshoot.go` (:120-260), `internal/handler/event_type_hosts.go` (:130-215)

- [ ] **Step 1 — failing tests** `troubleshoot_test.go`:
  - Member owns ET, adds victim as host via PUT hosts, calls troubleshoot → victim's busy/rules/overrides/windows NOT in response.
  - Watcher calls troubleshoot → only aggregate slots + own-host detail; no other hosts' `work_windows`, no `used_per_host` keyed by user.
  - Owner/admin calls → full detail for all hosts (unchanged).
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement disclosure rule: a caller may see host X's sensitive detail iff caller IS X, or caller is instance admin/owner. Everyone else gets: slots aggregate + `work_windows` coarsened or removed + limits shown as ET-level `used` only (drop `used_per_host`). Apply uniformly — remove the "manager sees all" branch that made add-victim-as-host work.
- [ ] **Step 4** — in `event_type_hosts.go`, require target consent or admin for adding a host: simplest = only owner/admin may add, and adding a host who isn't a team member is rejected — check current rules; if members can already add arbitrary users as hosts to THEIR OWN ET, gate it (host-add needs target to accept via invite, or caller must be admin). Pick minimal change that kills the injection path.
- [ ] **Step 5** — tests PASS.
- [ ] **Step 6** — commit `fix(security): scope troubleshooter detail to the inspected host's own viewer`

### Task 6: Slots public range clamp (fixes H6 — RESOURCE-EXHAUSTION)

**Files:**
- Modify: `internal/handler/slots_handler.go` (:680-724), `internal/slots/generate.go` (:240-290)

- [ ] **Step 1 — failing test** `slots_handler_test.go`: `from=0001-01-01&to=9999-12-31` → handler clamps `from` to today and `to` to `today + maxHorizon` (pick cap, e.g. 366 days or existing max-future setting); generation receives bounded range.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: in `parseDateRangeStr`, clamp `from` to `max(from, today)`, `to` to `min(to, from + maxRangeDays)`; add `ctx.Err()` checks inside `GenerateDetailed`'s per-day loop.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): bound public slot range and check context in generation`

### Task 7: MCP round-2 — boundary hardening + confirm redesign (fixes H7, M12, M13, M14, L5, L8)

**Files:**
- Modify: `internal/handler/mcp.go` (:80-100 wrapUntrusted, :120-230 serializers, :530-560 cancel gate, :172-178 get_event_type, :260-280 list_bookings, :595-650 notes/transcript), `internal/handler/mcp_oauth_authorize.go` (:290-300)

- [ ] **Step 1 — failing tests** `mcp_test.go`:
  - guest_note containing `__UNTRUSTED_DATA_END__` → output still has balanced markers (literal stripped/escaped inside payload).
  - ET `name`, host `Name`/`AvatarURL`, `LocationValue`, `ResourceNames` in outputs → wrapped.
  - `get_event_type` on private ET via member MCP token → not found (parity with REST `is_public` check).
  - `cancel_booking` with copied reason → confirm error does NOT contain the usable `confirm_token` value (or token is single-use/expiring and bound so re-issue by model alone can't satisfy it).
  - MCP notes/transcript: non-admin member host → same restriction as REST (`requireAdmin`) OR document+test intentional wider scope.
  - Token endpoint response built via `json.Marshal`, not concat.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement:
  - `wrapUntrusted`: strip/neutralize the marker literals inside input before wrapping (`strings.ReplaceAll` on both markers → e.g. `__UNTRUSTED_DATA_END__`→`_UNTRUSTED_DATA_END_` or escape as `＿` full-width).
  - Wrap remaining third-party fields listed in the finding.
  - Confirm redesign (pick simplest that breaks self-answering): option A — require `confirm=true` + `confirm_reason_echo` must DIFFER from stored text (echo typed by operator, not model-copied); option B — token TTL+single-use stored server-side and NOT returned in the error, only an opaque challenge id; the caller must fetch the token out-of-band (admin UI/API). Recommended B: issue `challenge_id`, store HMAC target server-side 10min, model cannot mint it.
  - Probe expansion: include `notes.content`, transcripts, booking answers, event-type descriptions in the verbatim-copy check.
  - `mcpGetEventType`: add `is_public OR caller hosts/is member of it` parity with `getEventTypeQuery`.
  - `mcp_oauth_authorize`: build token JSON via `json.Marshal`.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): harden mcp boundary and make cancel challenge non-self-answerable`

### Task 8: Stripe — cancelled-booking payment + price snapshot (fixes M6, M7, L9)

**Files:**
- Modify: `internal/handler/stripe_booking.go` (:85-135, :160-175), `internal/handler/booking_handler.go` (checkout creation ~:1140-1160, cancel path ~:2320-2360), `internal/handler/templates/book.html` (:405-418)
- New: `internal/db/migrations/00084_checkout_snapshot.sql` (`bookings.checkout_amount INTEGER`, `checkout_currency TEXT` or a `checkout_sessions` table if multi-attempt exists — check schema first)

- [ ] **Step 1 — failing tests** `booking_security_test.go`:
  - booking cancelled while Checkout open → signed completion arrives → booking stays cancelled, payment auto-refunded (or flagged), no confirmation dispatched.
  - ET price changed after Checkout created → completion still confirms against SNAPSHOT price (succeeds), not current price.
  - `?paid=1&session_id=cs_live_fake` → conversion event NOT emitted in rendered page (server-verified flag, e.g. `paidConfirmed` injected only after backend confirm).
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: snapshot amount/currency/session into booking at Checkout creation (migration 00084); `confirmPaidBooking` requires snapshot match AND `status != 'cancelled'` inside the conditional UPDATE — on cancelled, call refund + mark `payment_status='refunded'`; on `SessionStatus` expire/cancel, release hold. Page emits conversion only when server marks booking `paidConfirmed` (read from booking state or a verified one-time flag in URL signed by server).
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): reconcile late payments and snapshot checkout price`

### Task 9: LiveKit — recording races + handoff serialization (fixes M8, M9, L10)

**Files:**
- Modify: `internal/handler/livekit_recording.go` (:90-170), `internal/handler/livekit_room.go` (:360-390, demoteOtherHosts), maybe `internal/db/migrations/00085` if a unique-active-recording constraint is feasible

- [ ] **Step 1 — failing tests**:
  - Two concurrent `record/start` → exactly one active recording row + one egress; second gets 409.
  - `StopEgress` error → row stays `active`/`stopping`, banner stays, retry possible.
  - Two concurrent `reassign-host` (B and C) → after both settle, at least one host remains.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: per-room mutex (`sync.Map` keyed by room) or DB-level `INSERT ... WHERE NOT EXISTS active` conditional for start; stop propagates `StopEgress` error and only marks complete on confirmed egress end (or `stopping` state + webhook finalization); serialize the promote→demote sequence under the same per-room lock.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): serialize livekit recording and host handoff transitions`

### Task 10: Public booking GET — strip sensitive fields (fixes M5 — IDOR)

**Files:**
- Modify: `internal/handler/booking_handler.go` (:748-780 `toBookingJSON`, :1980-2000 `GetBooking`), `internal/server/server.go` (:535)

- [ ] **Step 1 — failing test**: unauthenticated `GET /v1/bookings/{id}` → response has NO `guest_note`, `location_value`, attendee PII; authed host still gets them. Decide contract: public response = `{id, status, start_at, end_at, event_type}` minimal view.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: `toPublicBookingJSON` for the unauthenticated route; check all callers that relied on the public payload (embed widget status checks, manage page prefill — grep `v1/bookings/` usage in embed.js/templates) and route them to manage-token or keep needed non-sensitive fields.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): strip sensitive fields from public booking read`

### Task 11: Archive — secondary-host upcoming-booking guard (fixes M2)

**Files:**
- Modify: `internal/handler/archive.go` (:50-100)

- [ ] **Step 1 — failing test** `archive_test.go`: member is secondary host on upcoming booking → archive rejected with conflict message listing the booking.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: reuse `DeleteUser`'s predicate (`bookings.host_id OR EXISTS booking_hosts.user_id upcoming`), run guard + archive write in one transaction.
- [ ] **Step 4** — test PASS.
- [ ] **Step 5** — commit `fix(security): block archive while member hosts upcoming bookings`

### Task 12: SMS — legacy plaintext sweep + recipient cooldown (fixes M10, M11, L13)

**Files:**
- Modify: `internal/worker/worker.go` (:430-450, :520-540), `internal/sms/sms.go` (:165-180)
- New migration (fold into 00084 or separate 00085): `UPDATE server_settings SET sms_twilio_token='' WHERE sms_twilio_token != '' AND sms_twilio_token_enc != ''` — verify worker lazy-migrate already writes enc before blanking; safest: boot-time sweep in worker setup that migrates+blanks all legacy values, not per-job.
- Modify: `internal/handler/booking_handler.go` (throttle ~:955) or worker — add destination-phone cooldown.

- [ ] **Step 1 — failing tests** `worker_sms_test.go`:
  - DB has `sms_twilio_token` plaintext + no sms jobs → after worker boot sweep, plaintext column empty, enc populated.
  - Two bookings same `sms_phone` within cooldown window → second sms.send skipped/queued-later with reason.
  - `sendTwilio` error body >1KB → stored error truncated + control chars stripped.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement: boot-time migration sweep in `New()` (reuse existing enc/decrypt helper, fail closed if key missing → keep plaintext unread rather than break sends); per-recipient cooldown: table or in-memory limiter keyed `sms|<normalized phone>` (e.g. 3/hour per phone) checked in worker before send; error body truncate to ~512 + sanitize.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): sweep legacy sms token and rate-limit per recipient`

### Task 13: Email/invite/misc LOWs (fixes L12, L14, L15, L16-partial)

**Files:**
- Modify: `internal/mailer/resend_inbound.go` (:130-140), `internal/mailer/smtp.go` (:290-330) + `internal/handler/email_settings.go` (:320-330 `email_from` validation), `internal/handler/test_email.go`, `internal/handler/invites.go` (:60-125)

- [ ] **Step 1 — failing tests**:
  - `email_from` with `\r\n` rejected at save.
  - `FetchReceived` validates `download_url` host belongs to Resend domain (or uses safe transport); fake URL → reject.
  - `SendTestEmail`/invite resend → counted by `emailSendLimiter` (destination-keyed).
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement the three fixes; reuse `netutil` safe transport and existing email validation helper.
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): validate email_from, guard resend fetch, limit test sends`

### Task 14: Server/middleware/CalDAV LOWs (fixes L2-in-part, L3, L4, L16, L17, L18)

**Files:**
- Modify: `internal/server/server.go` (:343, :391-406 — limiters for setup/oauth/authorize/GetInvite), `internal/server/middleware.go` (:84 panic log type-only, :302 default `frame-ancestors 'self'`), `internal/caldav/*.go` (propfind error URL redaction + restrict stored collection URL creds to origin host / block `http://`)

- [ ] **Step 1 — failing tests**:
  - `GET /v1/invites/{token}` after N requests/IP → 429.
  - Response headers on `/admin/` include `frame-ancestors 'self'` when `FRAME_ANCESTORS` unset.
  - Panic log record contains `%T` not the panic value.
  - CalDAV collection URL `http://` or cross-origin with creds → rejected/dropped.
- [ ] **Step 2** — run → FAIL.
- [ ] **Step 3** — implement all five (small, same-file-area).
- [ ] **Step 4** — tests PASS.
- [ ] **Step 5** — commit `fix(security): limit public token endpoints and harden headers/logs/caldav`

### Task 15: CLI secret input (fixes L19)

**Files:**
- Modify: `cmd/calnode/rotate_key.go` (:23), `cmd/calnode/recover_key.go` (:26)

- [ ] **Step 1**: read new platform secret from `CALNODE_NEW_ENCRYPTION_KEY` env or stdin prompt; reject argv form (or keep argv but warn + clear from history — prefer env/stdin, breaking argv is acceptable for a security CLI, document in usage).
- [ ] **Step 2** — test the command reads env path correctly (manual or small exec test).
- [ ] **Step 3** — commit `fix(security): accept platform secret via env/stdin not argv`

### Task 16: MCP token lifecycle (fixes L6, and residual L7 already covered in T7 — keep here if T7 didn't take it)

**Files:**
- Modify: `internal/handler/mcp_oauth.go` (:20-40), `internal/db/` grant storage

- [ ] **Step 1** — add absolute expiry to refresh grants (e.g. 90 days from first issue, stored `refresh_issued_at`); rotation past absolute expiry → reject.
- [ ] **Step 2** — failing test: refresh at day 91 → rejected.
- [ ] **Step 3** — test PASS.
- [ ] **Step 4** — commit `fix(security): add absolute expiry to mcp refresh grants`

---

## Final step (all tasks)

- [ ] `go build ./... && go vet ./...` clean
- [ ] `go test ./internal/handler -count=1` full suite green + `go test ./internal/booking ./internal/worker ./internal/server ./internal/mailer ./internal/caldav ./internal/livekit ...`
- [ ] `gofmt -l` clean, `git diff --check` clean
- [ ] `node tools/check-layout.mjs` PASS
- [ ] Update MEMORY.md + WORKSPACE-STATUS.md + project-tracker.yaml; mark this plan DONE
- [ ] Re-run `/vbs-scan-security` (round 3) → expect verdict PASS; archive both scan reports

## Suggested subagent waves (file-disjoint)

- **Wave 1:** T1+T2 (auth/oauth files), T4 (booking service), T6 (slots), T9 (livekit), T11 (archive)
- **Wave 2:** T7 (mcp — biggest), T8 (stripe+migration), T12 (sms/worker), T13 (mailer/invites), T14+T15 (server/middleware/caldav/cli)
- **Serial after both:** T3 (session/apikey — touches password files T1-adjacent), T5 (troubleshoot+event_type_hosts), T10 (booking_handler+server route), T16 (mcp_oauth)

Note overlaps to sequence carefully: `booking_handler.go` touched by T4, T8, T10, T12 — serialize those or assign to one agent. `server.go` touched by T2, T10, T14 — same agent preferred. `mcp.go`/`mcp_oauth*` = T7 + T16 same agent.
