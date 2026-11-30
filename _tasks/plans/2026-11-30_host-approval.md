# Plan — Port tính năng Host Approval (P1) từ calrs sang agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30

**Research ref**: [`../research/2026-11-30_calrs-feature-gap.md`](../research/2026-11-30_calrs-feature-gap.md)
**Ngày tạo**: 2026-11-30
**Trạng thái**: In Progress (code + unit test xong, chờ Docker verify)


## 1. Mục tiêu

Event type có thể bật "yêu cầu duyệt": booking mới vào trạng thái `pending`,
giữ chỗ tạm, host duyệt/từ chối từ dashboard hoặc link email, request quá hạn
tự động từ chối. Clean-room: chỉ theo spec hành vi (research §3), code Go mới
trên nền Calnode — không copy code calrs (D4).

## 2. Spec hành vi (từ docs calrs — nguồn duy nhất được dùng)

- Event type form: checkbox **Requires confirmation**. Khi bật hiện 2 option:
  - **Pending requests block the time slot** (mặc định BẬT)
  - **Request expiry** — thời gian tối đa một request chờ trước khi tự từ chối
- Booking pending → host duyệt → `confirmed` (chạy luồng xác nhận bình thường:
  ghi calendar, mail xác nhận, webhook); host từ chối → `declined` + mail cho
  guest; hết hạn → `expired`/auto-decline + mail.
- Mail cho guest gồm các dạng: request đang chờ duyệt, bị từ chối, hết hạn.
- Pending hold: khi `pending_blocks_slot=1`, slot bị giữ trong tính available.

## 3. Thay đổi phía Calnode

### Phase A — schema + state machine (backend)

- Migration mới `00074_host_approval.sql` (idempotent, `ALTER TABLE ... ADD
  COLUMN` có IF NOT EXISTS qua wrapper hiện có — check convention migrations):
  - `event_types`: `requires_confirmation INTEGER DEFAULT 0`,
    `pending_blocks_slot INTEGER DEFAULT 1`,
    `request_expiry_minutes INTEGER DEFAULT 1440`
  - `bookings`: mở rộng status CHECK — SQLite không sửa CHECK được → ghi
    status mới (`pending`, `declined`, `expired`) cần rebuild bảng hoặc tách
    cột `approval_status`. **Quyết định kỹ thuật đề xuất**: thêm cột riêng
    `approval_state TEXT DEFAULT 'none'` (`none|pending|approved|declined|
    expired`) trên bookings — tránh rebuild bảng bookings và tránh đụng index
    `status != 'cancelled'` đang dùng trong availability check.
- `bookings.conflict_pending` theo `approval_state='pending'` +
  `pending_blocks_slot` của event type → slot engine coi pending như busy.

### Phase B — booking flow

- `POST` booking (handler hiện có): nếu event type `requires_confirmation` →
  tạo booking `status='confirmed'` + `approval_state='pending'` (giữ
  `status='confirmed'` để không phá mọi đường đọc; chặn hiển thị/notify theo
  approval_state). KHÔNG gửi mail xác nhận/calendar write cho tới khi approve.
  - Gửi mail guest "request received", mail host có link approve/decline.
- Endpoint mới: `POST /api/bookings/{id}/approve`, `POST /api/bookings/{id}/
  decline` (host auth) + link token cho email (dùng cơ chế cancel/reschedule
  link hiện có nếu tái dùng được — check trước khi viết mới, luật §0.8).
- Worker job (đã có bảng `jobs`): kind `approval.expire` quét pending quá
  `request_expiry_minutes` → `expired` + mail.
- Webhook: emit sự kiện phù hợp (check danh mục event webhook hiện có — nếu
  chỉ có booking.created/cancelled thì thêm `booking.pending`,
  `booking.approved`, `booking.declined`).

### Phase C — UI + email + i18n

- Dashboard admin (frontend Svelte): mục Pending requests + nút
  Approve/Decline; event type form thêm 3 field trên.
- Email templates: request-received (guest), pending (host kèm link), declined
  (guest), expired (guest). Calnode có sẵn hệ template mail — mở rộng, không
  viết song song.

## 4. Tiêu chí verify (bắt buộc, luật §6)

1. `go build ./...` xanh; `go test ./internal/...` xanh (số test thật).
2. Chạy container trong Instabox: tạo event type bật requires_confirmation →
   guest book qua API/UI → booking `approval_state=pending` → host approve →
   `approved` + mail/log xác nhận; decline → `declined`; expire job chạy được.
3. Slot engine: pending + `pending_blocks_slot=1` làm slot biến mất;
   `=0` thì không.
4. Gate `node tools/check-layout.mjs` PASS; không dòng `**Tác giả**` thiếu.

## 5. Câu hỏi còn mở cho anh (không chặn Phase A)

- SMS notify cho approval? (P5 chưa làm — tạm chỉ email.)
- Expiry mặc định 1440 phút (24h) có hợp không, hay để trống = không hết hạn?
  Đề xuất: trống/0 = không hết hạn, anh set khi cần.
