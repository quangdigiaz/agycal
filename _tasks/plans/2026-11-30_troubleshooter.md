# Plan — P7: availability troubleshooter (clean-room từ spec calrs)

**Tác giả**: Devin (Devin) · **Ngày tạo**: 2026-11-30 · **Trạng thái**: DONE (2026-11-30, commit `5a233bf`)

**Research ref**: [`../research/2026-11-30_calrs-feature-gap.md`](../research/2026-11-30_calrs-feature-gap.md)

## 1. Spec hành vi

calrs/cal.com có màn "troubleshooter": host chọn một ngày, tool giải thích vì
sao slot trống/không trống — rule tuần nào áp dụng, override (day off /
custom hours), booking + calendar busy nào đang chặn, giới hạn nào đã chạm.
Calnode không có gì tương đương: host nhìn trang booking trống mà không biết
nguyên nhân (6 nguồn: weekly rules, overrides, busy bookings, external
calendar, resource pool, frequency caps, min notice).

## 2. Thiết kế

`GET /v1/event-types/{slug}/troubleshoot?date=YYYY-MM-DD&tz=IANA` —
RequireAuth; ai xem được event type thì xem được diagnosis (owner, assigned
host, admin; + watcher — receptionist là đối tượng chính của tool này).
Trả về breakdown theo nguồn, không gộp:

```jsonc
{
  "date": "2026-12-01",
  "event_type": {duration_minutes, slot_interval_minutes, buffer_*, min_notice_minutes, max_future_days, routing_mode},
  "hosts": [{
    "id","name","role","timezone",
    "weekly_rules": [{start,end}],        // rule khớp thứ của ngày đó
    "override": {is_available,start,end} | null,
    "work_windows": [{start,end}],        // ResolveDayWindows — giờ làm thực tế
    "busy": [{start,end,"source"}],       // booking | calendar | resource
    "degraded": bool                      // gcal free/busy lỗi
  }],
  "limits": [{window,cap,used}],          // chỉ khi ET set cap
  "min_notice": {minutes, blocks_date},
  "slots": [{start,end,host_ids}]         // slot bookable thật của ngày
}
```

Busy gắn `source`: `booking` (booking_hosts), `calendar` (external free/busy
trừ own events — cùng logic hostAvailability), `resource` (pool cạn).

## 3. File đụng vào

- `internal/handler/troubleshoot.go` (mới) + route trong `server.go`
- `internal/handler/troubleshoot_test.go`
- `frontend/src/lib/api.ts` + `frontend/src/routes/event-types/[id]/+page.svelte`
  (nếu editor có chỗ hợp) HOẶC trang riêng — xem cấu trúc admin trước khi chốt;
  en+fr keys.

## 4. Verify

- Unit: day-off override → work_windows rỗng; booking busy → đúng source;
  cap chạm → used==cap; non-host/non-admin → 404/403.
- Instabox: ET + rules + override day off → troubleshoot trả đúng lý do;
  đặt 1 booking → busy xuất hiện; limit_per_day=1 cạn → limits.used==cap.

## 5. Kết quả verify thật (container `agycal-ts`:3009, code commit `5a233bf`)

- ET `limit_per_day=2`, `min_notice=2880`, rules 09:00–17:00 mọi ngày:
  `hosts[0].weekly_rules=["09:00–17:00"]`, `work_windows` đầy, `slots` đầy.
- Book 1 slot → `busy` có `{source:"booking"}`; `limits:[{window:day,cap:2,used:1}]`.
- Override `day_off` → `override.is_available=false`, `work_windows:[]`,
  `slots:[]`.
- `min_notice.blocks_date`: false ở +7d, true ở +1d.
- Thiếu `date` → 400; không auth → 401.
- UI: tab "Troubleshoot"/"Diagnostic" cuối editor, lazy-load theo date.
- Hạn chế: ET inactive/private → `slots` rỗng (computeSlots chỉ nhận
  bookable ET) nhưng breakdown vẫn đầy đủ; busy `calendar` chỉ hiện khi có
  provider nối (`getCal()`), chưa verify phần đó trên box (không có calendar
  connection trong container test).
