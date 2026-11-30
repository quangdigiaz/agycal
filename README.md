# agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


**agycal** là hệ thống **đặt lịch / scheduling tự host** — một binary Go duy
nhất, lưu trữ SQLite, chạy được trong một container Docker nhỏ. Phát triển
từ nền [Calnode](https://github.com/Calnode/calnode) (Apache-2.0) với các tính
năng mở rộng được **re-implement clean-room** theo spec hành vi của calrs:
host approval (duyệt lịch), shared resources (phòng/ghế), frequency limits
(giới hạn số lượt đặt theo ngày/tuần/tháng/năm, kể cả per-member).

> Mục tiêu sản phẩm: booking link mở public, host duyệt/từ chối qua email hoặc
> dashboard, phòng họp/ghế dịch vụ là tài nguyên có sức chứa, AI agent đặt lịch
> qua MCP, thanh toán Stripe, nhúng vào website bằng một dòng script, và đo
> conversion qua GTM/GA4 dataLayer.

## Tính năng chính

- **Trang đặt lịch public** theo slug event type, đa ngôn ngữ (i18n), embed
  widget vào site ngoài.
- **Routing**: fixed / round-robin (even, priority, soonest) / collective /
  host tùy chọn; availability rules theo tuần + date overrides + time off.
- **Host approval** (P1): booking `pending` → host approve/decline qua API,
  pending giữ chỗ theo `pending_blocks_slot`, tự hết hạn theo
  `request_expiry_minutes` (worker sweep + email + webhook lifecycle).
- **Shared resources** (P2): phòng/ghế/máy có `capacity`, event type link
  `resource_ids`; claim trong cùng transaction booking — pool cạn thì slot
  không được offer.
- **Frequency limits** (P3a): `limit_per_day/week/month/year` trên event type
  (cửa sổ UTC, week = ISO), `limit_per_member` đếm riêng từng host xuyên mọi
  event type; lỗi riêng `ErrFrequencyLimitReached` → HTTP 422.
- **Booking controls**: buffer trước/sau, min notice, booking window,
  max active bookings/invitee, seat limit, custom intake questions.
- **Thanh toán**: Stripe (thu cọc/đủ tiền), refund, payment-hold sweep.
- **Tích hợp**: Google Calendar / Microsoft 365 / CalDAV free-busy + ghi sự
  kiện, Zoom/LiveKit meeting link, webhooks có retry, REST API key, MCP tools,
  conversational booking assistant, GTM `dataLayer` events, SMTP/Resend mail.
- **An toàn**: honeypot chống bot, per-email throttle, idempotency key,
  API key hash, secrets trong keystore mã hóa, fail-closed khi thiếu config.

## Stack

Go (server + template mail), SQLite + Goose migrations, Svelte 5 + Vite
frontend (pnpm), chiến lược "một process" — không cần Redis/broker ngoài.

## Chạy nhanh (Docker)

```bash
docker run -d --name agycal -p 3000:3000 \
  -v agycal-data:/app/data ghcr.io/quangdigiaz/agycal:latest
# Mở http://localhost:3000 → /admin/ để setup lần đầu (tạo owner + API key)
```

Build từ source:

```bash
docker build -t agycal:test .
docker run -d -p 3000:3000 -v $(pwd)/data:/app/data agycal:test
```

## Phát triển

```bash
# Frontend (bắt buộc trước khi go build — assets embed vào binary)
cd frontend && pnpm install && pnpm run build && cd ..

go build ./...            # build
go vet ./...              # lint
go test ./internal/...    # test

# Kiểm cấu trúc + link tài liệu workspace (gate bắt buộc với thay đổi .md)
node tools/check-layout.mjs
```

API key đầu tiên: `POST /v1/setup` (một lần) — xem `internal-docs/` và
`docs/` cho REST surface. Tài liệu chi tiết upstream:
[`README.upstream.md`](README.upstream.md).

## Giấy phép & nguồn gốc

- **Apache-2.0** — xem [`LICENSE`](LICENSE). Fork của Calnode; giữ remote
  `upstream` để merge bản vá sau này (D7 trong `docs/DECISIONS.md`).
- Tính năng mở rộng (approval, resources, limits, watchers) được viết lại
  **clean-room** từ spec hành vi công khai của calrs — **không** copy hay
  decompile code AGPL (D4).

## Workspace

Repo này **là** workspace: luật (`AGENTS.md`), trạng thái
(`WORKSPACE-STATUS.md`), sổ tay (`MEMORY.md`), quyết định
(`docs/DECISIONS.md`), research/plan/nhật ký (`_tasks/`) — tất cả commit cùng
code. Đọc đầu phiên theo `AGENTS.md` §2.
