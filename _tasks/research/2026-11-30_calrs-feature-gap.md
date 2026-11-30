# Research — Gap analysis: tính năng calrs còn thiếu ở Calnode (để port)

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


## 1. Câu hỏi

calrs có những tính năng nghiệp vụ nào mà Calnode chưa có, cần port sang agycal
theo D1/D8? Mỗi tính năng: hành vi (spec — chỉ từ docs + quan sát, D4), bằng
chứng Calnode chưa có, độ lớn ước lượng, thứ tự đề xuất.

## 2. Bằng chứng

- Danh sách tính năng calrs v2: `README.md` của `olivierlambert/calrs`
  (docs/src/features.md trỏ các guide con). Đây là docs public mô tả hành vi —
  không đọc `src/` calrs để chép code (luật clean-room D4).
- Kiểm chứng trong code Calnode đã merge vào repo (`internal/`):
  - `internal/db/migrations/00001_initial_schema.sql`: bookings.status CHECK chỉ
    `('confirmed','cancelled')` (dòng 111–112); event_types có
    `buffer_before/after_minutes`, `min_notice_minutes`, `max_future_days`,
    `max_active_bookings`, `seat_limit` — **buffer/min-notice/horizon/limits
    đã có sẵn**.
  - `availability_overrides` + reason `day_off`/`custom_hours`
    (migrations 00001, 00009) — **time off/date override đã có**.
  - `grep -rin "twilio|sms" internal/` → 0 file xử lý SMS — **không có SMS**.
  - `grep -rin "pending|approve"` trong `booking_handler.go` chỉ ra webhook/payment
    pending — **không có luồng duyệt booking**.
  - `grep -rin "room|resource"` → chỉ livekit_room/OAuth resource — **không có
    phòng/ghế bookable**.
  - `host_note|internal_note` → không thấy — **ghi chú host riêng chưa chắc có**
    (cần xác minh thêm ở UI/API).

## 3. Gap list (spec hành vi từ docs calrs)

| # | Tính năng | Hành vi calrs (spec) | Calnode hiện tại | Độ lớn |
|---|---|---|---|---|
| P1 | **Host approval** | Booking vào trạng thái pending, giữ chỗ tạm (pending hold), host duyệt/từ chối, request hết hạn + nhắc duyệt | status chỉ confirmed/cancelled — chưa có | Lớn: state machine + hold + expiry + mail |
| P2 | **Shared rooms & resources** | Phòng/ghế là tài nguyên bookable, gắn vào event type/host, tránh trùng tài nguyên giữa các booking | Chỉ có livekit_room (phòng video) | Lớn: bảng mới + conflict check + UI |
| P3 | **Watcher teams** | Nhóm watcher thấy booking và có thể claim/nhận lịch | Có round-robin/collective/priority, không có claim | Trung bình |
| P4 | **Frequency limits** | Giới hạn số booking/ngày-tuần-tháng-năm, kể cả per-member trong team | Chỉ `max_active_bookings` tổng | Trung bình |
| P5 | **SMS** | Twilio/GatewayAPI/seven.io/webhook gateway, daily limit theo billed segment | Không có (mailer resend) | Trung bình (có thể nối qua webhook→n8n thay) |
| P6 | **Host-only notes** | Ghi chú riêng chỉ host thấy, tách guest notes | Chưa xác minh — guest notes có | Nhỏ |
| P7 | **Availability troubleshooter** | Công cụ chẩn đoán vì sao slot trống/không trống | Không thấy | Nhỏ–trung |
| P8 | **Tiếng Việt `vi.json`** | (yêu cầu riêng của anh, không phải calrs) | 11 ngôn ngữ, chưa có vi | Nhỏ — làm CUỐI theo D8 |

## 4. Đã có sẵn ở Calnode (KHÔNG port — tránh viết song song, luật §0.8)

Buffer before/after, min notice, booking horizon (`max_future_days`),
`max_active_bookings`, seat_limit, time off/date overrides
(`availability_overrides`), routing Fixed/Round-robin/Collective/Priority,
custom questions, embed 3 kiểu, GTM dataLayer, webhooks + retry, REST API,
MCP, Stripe, Google/Outlook/CalDAV sync.

## 5. Khuyến nghị thứ tự

1. **P1 Host approval trước** — Spa/Nha khoa cần lễ tân duyệt hẹn; thay đổi
   state machine booking nên làm sớm, các tính năng sau (resources, watchers)
   đều đụng vào booking lifecycle, làm approval trước đỡ conflict.
2. **P2 Resources** — feature lớn thứ hai, độc lập schema.
3. P3/P4 sau; P5 SMS có thể thay bằng webhook→n8n→ZNS (hỏi anh có cần SMS
   native không); P6/P7 nhét khi tiện; P8 vi.json cuối theo D8.

## 6. Chưa biết (ghi thẳng)

- Chưa xác minh host-only notes ở Calnode có thật hay không (cần đọc
  `internal/handler/booking_handler.go` kỹ hơn hoặc check API).
- Spec chi tiết của từng tính năng (field, trạng thái, edge case) sẽ được
  viết trong từng plan trước khi code — research này chỉ là gap map.
- calrs "pending slot holds" giữ chỗ thế nào khi hết hạn mà chưa duyệt —
  chi tiết sẽ khảo sát ở bước plan P1 bằng docs + chạy thử bản calrs nếu cần.
