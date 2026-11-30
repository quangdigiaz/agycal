# Plan — P6: host-only notes + guest note (clean-room từ spec calrs)

**Tác giả**: Devin (Devin) · **Ngày tạo**: 2026-11-30 · **Trạng thái**: DONE (2026-11-30, commit `30aaf63`)

**Research ref**: [`../research/2026-11-30_calrs-feature-gap.md`](../research/2026-11-30_calrs-feature-gap.md)

## 1. Spec hành vi

calrs tách 2 loại ghi chú trên booking: **guest note** (khách nhập lúc đặt —
"chia sẻ điều gì giúp host chuẩn bị") và **host-only note** (ghi chú nội bộ
chỉ host thấy, không bao giờ lộ ra public/manage/MCP output của khách).
Xác minh trong code: Calnode chưa có cả hai (`bookings` không có cột note,
`booking_attendees` chỉ name/email/tz/locale/phone; bảng `notes` hiện có là
meeting-notes AI của notetaker — domain khác, không đụng vào).

## 2. Thiết kế

- Migration `00080_host_notes.sql`: `bookings.guest_note`,
  `bookings.host_note` (TEXT NOT NULL DEFAULT '').
- `booking.Booking` +2 field; `bookingColumns`/`scanBooking` mở rộng;
  `CreateParams.GuestNote` ghi khi Create; `Service.SetHostNote(userID,id,note)`
  scope theo `booking_hosts` (mọi host của booking), ErrNotFound khi không
  thấy/không phải host.
- REST: `POST /v1/bookings` nhận `note` (≤4000, trim) → guest_note;
  `PATCH /v1/bookings/{id}/note` (RequireAuth, host-scoped) → host_note.
- JSON: `guest_note` vào `bookingJSON` (hiện cả manage/public — là note của
  chính khách); `host_note` **không** đi qua `toBookingJSON` dùng chung — chỉ
  populate ở `ListBookings` (RequireAuth) + response của PATCH.
- Assistant + MCP: tool `book`/`create_booking` nhận `note` → guest_note.
- UI: book.html + embed.js thêm textarea optional `note` + key i18n
  `guest_note_label` ×12 locale; admin bookings expanded row hiển thị
  guest_note + editor host_note (Textarea + Save, en+fr).
- Email/webhook **không** đổi ở v1 (ghi rõ hạn chế trong MEMORY).

## 3. File đụng vào

- `internal/db/migrations/00080_host_notes.sql` (mới)
- `internal/booking/booking.go`, `service.go` (+`notes_test.go` hoặc trong test hiện có)
- `internal/handler/booking_handler.go` (req field, PATCH endpoint, list populate)
- `internal/handler/booking_assistant.go`, `mcp.go` (tham số note)
- `internal/server/server.go` (route)
- `internal/handler/templates/book.html`, `internal/handler/embed.js`
- `internal/i18n/locales/*.json` ×12
- `frontend/src/routes/bookings/+page.svelte`, `frontend/src/lib/api.ts`, en/fr

## 4. Verify

- Unit: guest_note lưu khi create, SetHostNote host-scope (host khác →
  ErrNotFound), host_note không xuất hiện trong public GetBooking JSON.
- Instabox: book với `note` → admin list thấy guest_note; PATCH note →
  GET list thấy host_note; GET public booking → không có host_note.

## 5. Kết quả verify thật (container `agycal-notes`:3008, code commit `30aaf63`)

- Book `note` → create response + authed list + public GET đều có
  `guest_note`; public GET KHÔNG có `host_note`.
- `PATCH /v1/bookings/{id}/note` → `{"host_note":...}`, list authed thấy;
  PATCH không auth → 401; note >4000 → 400 (cả public lẫn PATCH); PATCH `""`
  → xoá sạch (omitted).
- Manage page (booker view): `guest_note` hiển thị, `host_note` không lộ.
- Bug bắt được nhờ verify: `Service.Create` insert `guest_note` nhưng struct
  trả về bỏ sót field → response create mất note; đã vá (`service.go`).
- Manage page bổ sung hiển thị `guest_note` (đúng comment "shown wherever
  the booking is shown").
