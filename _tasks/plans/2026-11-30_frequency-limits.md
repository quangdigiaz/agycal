# Plan — P3: Frequency limits + Watcher teams (port clean-room từ calrs)

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30

**Research ref**: [`../research/2026-11-30_calrs-feature-gap.md`](../research/2026-11-30_calrs-feature-gap.md)
**Ngày tạo**: 2026-11-30
**Trạng thái**: In Progress

## 1. Spec hành vi (từ docs calrs, clean-room — KHÔNG copy code)

calrs cho phép đặt "booking limits" trên event type:

- Giới hạn số booking tối đa **per day / week / month / year**.
- Trong team event type, giới hạn có thể áp **per member** (mỗi nhân viên
  chỉ bị book tối đa N lần trong cửa sổ, thay vì cả event type).
- Vượt giới hạn → slot không được offer / booking bị từ chối.
- Booking bị huỷ/từ chối/hết hạn thì giải phóng quota.

Phần "watcher teams" (P3 phụ trong gap list): nhóm watcher thấy booking
và có thể claim/nhận lịch — tách thành phase con phía sau trong plan này.

## 2. Phạm vi phase này

**P3a — Frequency limits** (làm trước):

- Migration `00077_frequency_limits.sql`:
  - `event_types.limit_per_day/week/month/year INTEGER NULL` (NULL = không giới hạn)
  - `event_types.limit_per_member INTEGER NOT NULL DEFAULT 0`
- Semantics:
  - Đếm bookings **bắt đầu** trong cửa sổ lịch chứa `start_at` (day = ngày UTC
    của start; week = ISO Mon–Sun; month/year = theo lịch UTC). Ghi rõ lựa chọn
    UTC — khớp quy tắc §5 lưu/so sánh UTC; timezone host ở rìa ngày là edge case
    chấp nhận được, ghi vào "còn mở".
  - Đếm: status != cancelled, approval_state NOT IN (declined, expired) — cùng
    predicate với pending_blocks_slot ở P1 (pending chỉ tính khi event type của
    NÓ bật pending_blocks_slot — reuse subquery đã có).
  - `limit_per_member = 1`: đếm bookings mà **từng host được assign** tham gia
    (qua `booking_hosts`) trên MỌI event type — use case "bác sĩ tối đa 8
    ca/ngày" xuyên dịch vụ. Chọn semantics này vì đây là nghĩa hữu dụng nhất cho
    clinic/spa; ghi vào DECISIONS nếu cần.
  - Check **trong tx** của `Create` (cùng chỗ `MaxActivePerInvitee`) →
    `ErrFrequencyLimitReached` mới; map 409 ở cả 2 call site.
  - Slots side: sau khi engine ra slot, lọc các slot nằm trong cửa sổ đã full
    (per-ET: count theo ET; per-member: slot còn được offer nếu CÒN ÍT NHẤT một
    host trong `host_ids` chưa chạm cap).
- API: 5 field mới trong `eventTypeJSON` + create/patch.
- UI admin: 4 ô số + checkbox per-member trong tab Scheduling (kế block
  resources vừa thêm).
- Test unit: đếm đúng cửa sổ (day tuần tự, week ISO, month boundary), release
  sau cancel/decline/expiry, per-member qua booking_hosts, race (count trong tx).

**P3b — Watcher teams** (phase con sau — scope riêng):

- Bảng `event_type_watchers` (hoặc role='watcher' trên event_type_hosts — cần
  research thêm semantics calrs: watcher thấy + claim). Claim = watcher tự
  assign làm host của một booking/pool. Notification tới watchers khi có
  booking mới.
- Chi tiết sẽ viết ở phase-02 file nếu P3a xong.

## 3. File đụng vào

- `internal/db/migrations/00077_frequency_limits.sql` (mới)
- `internal/booking/service.go`: `CreateParams` + limit checks trong tx + error mới
- `internal/handler/booking_handler.go`: `bookableEventType` + truyền limits vào CreateParams (2 site)
- `internal/handler/slots_handler.go`: lọc slot theo window counts
- `internal/handler/event_type.go`: 5 field JSON + columns + scan + insert + update + duplicate copy (INSERT..SELECT columns)
- `frontend/.../event-types/[slug]/+page.svelte` + `en.json`: UI Scheduling
- `internal/booking/limits_test.go` (mới)

## 4. Tiêu chí verify

- Unit: `go test ./internal/booking ./internal/handler` xanh, test cover đủ edge.
- Docker Instabox: đặt limit_per_day=1 → booking 1 OK → booking 2 cùng ngày 409;
  ngày khác 201; limit_per_member trên ET team → host A chạm cap, host B vẫn được.
- `node tools/check-layout.mjs` PASS; memory/status/tracker cập nhật.
