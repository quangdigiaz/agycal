# Plan — Port P2: Shared Resources (phòng/ghế/tài nguyên) từ spec calrs

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30

**Research ref**: [`../research/2026-11-30_calrs-feature-gap.md`](../research/2026-11-30_calrs-feature-gap.md)
**Ngày tạo**: 2026-11-30
**Trạng thái**: In Progress


## 1. Mục tiêu

Spa/Nha khoa cần: hẹn đặt qua event type phải chiếm một **tài nguyên dùng chung**
(phòng, ghế, máy) — hai booking chồng lấn không được dùng cùng một tài nguyên
vượt capacity. Clean-room từ spec calrs: không đọc/copy src AGPL (D4).

## 2. Spec hành vi (từ docs public calrs)

- Resource là thực thể chia sẻ (phòng/ghế) có capacity (mặc định 1).
- Event type có thể liên kết 1..N resource: khi đặt, hệ thống chọn resource
  nào còn trống trong khung giờ đó (pool — hợp "3 phòng giống nhau").
- Booking chiếm resource suốt `start_at..end_at` (+ buffer của event type nếu
  có — v1: chỉ khoảng booking, buffer resource để sau nếu cần).
- Huỷ/từ chối/hết hạn booking nhả resource ngay.
- Slots endpoint không hiện slot khi TẤT CẢ resource liên kết đều hết chỗ.

## 3. Thiết kế (native Calnode, SQLite)

Bảng mới (migration 00076):

- `resources` (id, user_id, name, description, capacity INT DEFAULT 1, created_at)
- `event_type_resources` (event_type_id, resource_id) — link N:N
- `booking_resources` (booking_id, resource_id) — resource đã chiếm

Luồng `booking.Service.Create` (trong tx hiện có, cùng mức atomic với hostBusy):

1. Load resource liên kết của event type; nếu không có → bỏ qua (tương thích cũ).
2. Với mỗi resource: đếm booking chồng lấn đang chiếm nó
   (`status != 'cancelled'` + `approval_state NOT IN (declined, expired)` +
   pending tôn trọng `pending_blocks_slot` giống hostBusy). Resource "free" nếu
   count < capacity.
3. Không resource nào free → `ErrDoubleBooked`. Chọn resource free đầu tiên →
   insert `booking_resources`.

Slots: `hostAvailability`/`slots_handler` thêm "resource-full" busy intervals —
tính trong Go: với mỗi resource, các khoảng count >= capacity; giao nhau của tất
cả resource = slot bị chặn.

API: `GET/POST/PATCH/DELETE /v1/resources[/id]` (RequireAuth, owner-scope như
booking.Cancel — chỉ owner/admin); event-type JSON thêm `resource_ids`.

## 4. Phạm vi v1

- Email/webhook: không đổi (resource có trong booking JSON qua `resources`).
- UI admin: API trước, UI Svelte sau (cùng debt với approval fields).
- Không đụng `hostBusy` hiện có — resource check là tầng bổ sung trong cùng tx.

## 5. Tiêu chí verify

- `go test ./internal/booking` (test mới: capacity, pool pick, release on
  decline/cancel, overlap nửa chừng).
- `go test ./internal/handler ./internal/worker` xanh.
- Docker Instabox: build image, tạo resource + event type liên kết, đặt 2
  booking trùng giờ → cái thứ 2 chọn resource khác / 409 khi hết chỗ; decline
  → đặt lại được.
- `node tools/check-layout.mjs` PASS.
