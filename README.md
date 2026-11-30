# agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


**agycal** is a **self-hosted booking & scheduling system** — a single Go
binary with embedded SQLite storage that runs in one small Docker container.
It is built on [Calnode](https://github.com/Calnode/calnode) (Apache-2.0) and
extended with features **clean-room re-implemented** from the public behavioral
spec of calrs: host approval, shared resources, booking frequency limits,
watcher teams, and SMS notifications.

> Product goal: a public booking link where hosts approve or decline requests
> by email or dashboard, rooms and chairs are capacity-tracked resources,
> AI agents can book through MCP, Stripe takes payments, a one-line script
> embeds the calendar on any website, and conversions are measurable through
> the GTM/GA4 dataLayer.

## Key features

- **Public booking pages** per event-type slug, fully localized (i18n), plus
  an embeddable widget for external sites and a conversational booking
  assistant (optional LLM layer).
- **Routing**: fixed / round-robin (even, priority, soonest) / collective /
  optional hosts; weekly availability rules + date overrides + time off.
- **Host approval**: bookings can start as `pending`; the host approves or
  declines via API, pending requests hold the slot (`pending_blocks_slot`)
  and expire automatically (`request_expiry_minutes` worker sweep + email +
  webhook lifecycle events).
- **Shared resources**: rooms/chairs/equipment with `capacity`, linked to
  event types via `resource_ids`; claimed inside the booking transaction so
  an exhausted pool stops offering the slot.
- **Frequency limits**: `limit_per_day/week/month/year` per event type
  (UTC windows, ISO weeks) and `limit_per_member` counting each host across
  all event types; violations return HTTP 422 `err_frequency_limit` on REST,
  the assistant and MCP.
- **Watcher teams**: non-host members who see an event type's bookings, get
  host-style notifications (no calendar invite), and can claim the host seat
  via `POST /v1/bookings/{id}/claim`.
- **SMS notifications**: confirmations and reminders via a pluggable provider
  (`log` for dev, generic `webhook` for n8n/ZNS/any HTTP gateway, `twilio`),
  billed-segment accounting in `sms_log` with a daily cap; bookers supply a
  dedicated `sms_phone` (falls back to the phone-call number).
- **Booking controls**: buffers before/after, minimum notice, booking window,
  max active bookings per invitee, seat limits, custom intake questions.
- **Payments**: Stripe checkout (deposits or full price), refunds,
  payment-hold sweep.
- **Integrations**: Google Calendar / Microsoft 365 / CalDAV free-busy and
  event writes, Zoom/LiveKit meeting links, webhooks with retry, REST API
  keys, MCP tools, GTM `dataLayer` events, SMTP/Resend mail.
- **Safety**: honeypot anti-bot, per-email throttle, idempotency keys,
  hashed API keys, secrets in an encrypted keystore, fail-closed on missing
  config.

## Stack

Go (server + templated transactional mail), SQLite with Goose migrations,
Svelte 5 + Vite admin frontend (pnpm), and a deliberate single-process
design — no external Redis/broker required.

## Quick start (Docker)

```bash
docker run -d --name agycal -p 3000:3000 \
  -v agycal-data:/app/data ghcr.io/quangdigiaz/agycal:latest
# Open http://localhost:3000 → /admin/ for first-time setup (owner + API key)
```

Build from source:

```bash
docker build -t agycal:test .
docker run -d -p 3000:3000 -v $(pwd)/data:/app/data agycal:test
```

## Development

```bash
# Frontend first — assets are embedded into the Go binary at compile time
cd frontend && pnpm install && pnpm run build && cd ..

go build ./...            # build
go vet ./...              # lint
go test ./internal/...    # tests

# Workspace structure + doc-link gate (required for .md changes)
node tools/check-layout.mjs
```

First API key: `POST /v1/setup` (one time). See `internal-docs/` and `docs/`
for the REST surface; detailed upstream documentation lives in
[`README.upstream.md`](README.upstream.md).

## License & provenance

- **Apache-2.0** — see [`LICENSE`](LICENSE). Fork of Calnode with the
  `upstream` remote kept for future merges (D7 in `docs/DECISIONS.md`).
- The extension features (approval, resources, limits, watchers, SMS) were
  written **clean-room** from calrs' public behavioral spec — no AGPL code
  was copied or decompiled (D4).

## Workspace

This repo **is** the workspace: rules (`AGENTS.md`), status
(`WORKSPACE-STATUS.md`), handoff log (`MEMORY.md`), decisions
(`docs/DECISIONS.md`), and research/plans/journals (`_tasks/`) are all
committed alongside the code. Session-start reading order: `AGENTS.md` §2.
