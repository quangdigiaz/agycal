# MEMORY.md — sổ tay bàn giao: agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


**Task**: khởi tạo workspace + chốt nền tảng sản phẩm agycal
**Repo**: `/c/Claude/Projects/agycal` — repo **là** workspace root (đổi tên từ
`agymail` theo D5)
**Ngày tạo**: 2026-11-30
**Vai trò**: lượt sau **đọc trước khi code**, **ghi lại sau khi xong**. File này là
cuốn sổ **duy nhất**, nằm trong repo, commit cùng code.

---

## 1. Đọc gì trước khi làm

| Cần gì | File |
|---|---|
| Luật duy nhất (vị trí file, quy trình, commit) | `AGENTS.md` |
| Quy trình + chỗ đặt code + lệnh | `AGENTS-DEV.md` |
| Ranh giới kiến trúc (stub — chờ fork) | `ARCHITECTURE.md` |
| Quyết định đã chốt / còn mở | `docs/DECISIONS.md` |
| Trạng thái workspace | `WORKSPACE-STATUS.md` |
| Hồ sơ + văn phong người dùng | `OWNER-PROFILE.md` |

## 2. Trạng thái (phần do người viết)

| Hạng mục | Trạng thái | Ghi chú |
|---|---|---|
| Cấu trúc repo = workspace, một tầng | ✅ | D0b, 2026-11-30 |
| Luật duy nhất (một `AGENTS.md`) | ✅ | Kế thừa luật từ agymem |
| Memory trong repo (`MEMORY`, `_tasks/`, tracker) | ✅ | Commit cùng repo |
| Gate `check-layout.mjs` | ✅ | PASS cả trước và sau rename |
| Đổi tên `agymail` → `agycal` | ✅ | sed toàn bộ file + thư mục, D5 |
| Chốt nền: fork Calnode (Apache-2.0) | ✅ | D1–D3 |
| Luật clean-room cho port calrs | ✅ | D4 — cấm copy/decompile code AGPL |
| Code / fork Calnode | ✅ | Giữ full history + remote `upstream` (D7) |
| Calnode chạy thật trên Instabox | ✅ | ghcr image, `/admin/` HTTP 200 (commit a06846f) |
| Port P1: host approval | ✅ | Verify thật Instabox (commit 4c24c29) |
| Port P2: resources/rooms | ✅ | Verify thật Instabox (0030315 + follow-ups c2cae40/a4e8345) |
| Port P3a: frequency limits | ✅ | Verify thật Instabox (e195ff9) |
| Port P3b: watcher teams | ✅ | Verify thật Instabox (9a5ae97) |
| Port P5: SMS confirm/remind | ✅ | Verify thật Instabox (c84d381 + e06c5ff) |
| Port P6: guest + host-only notes | ✅ | Verify thật Instabox (30aaf63) |
| Port P7: availability troubleshooter | ✅ | Verify thật Instabox (5a233bf) |
| P8: `vi.json` | ✅ | Verify thật server local :3011 (`?lang=vi` + `Accept-Language: vi`) |

## 3. Việc kế tiếp

Hết chuỗi port theo D8. Còn việc vận hành: commit + push các commit đang
ahead origin (chờ anh Quang duyệt); dọn container `agycal-notes`:3008 +
`agycal-ts`:3009 trên box khi không cần nữa.

## 4. Quyết định đã chốt

- D0a–D0c, D1–D5 (2026-11-30) — chi tiết `docs/DECISIONS.md`. Quan trọng nhất:
  sản phẩm = fork Calnode; port calrs chỉ bằng clean-room.

## 5. Bẫy đã gặp

- AGPL contamination: đề xuất dùng `morluto/rea` decompile calrs lấy code đã bị
  gạt — code phục hồi vẫn là derivative work AGPL. Clean-room: spec hành vi từ
  docs + quan sát chạy thử, code Go mới.

## 6. Nhật ký

- 2026-11-30: khởi tạo repo theo layout agymem (8 file gốc + `docs/DECISIONS.md`
  + `_tasks/` 6 thư mục + `tools/check-layout.mjs` + `.gitignore`/`.gitattributes`/
  `LICENSE`). Chiều: chốt fork Calnode, rename `agymail`→`agycal` (sed toàn bộ
  file), cập nhật DECISIONS D0–D8. Verify: gate PASS 2 lần (trước/sau rename).
  Còn mở: chưa commit, chưa remote, chưa nhập code Calnode.
- 2026-11-30 (tối): merge Calnode giữ history (D7), test Docker Instabox OK
  (`/admin/` 200). Research `_tasks/research/2026-11-30_calrs-feature-gap.md` +
  plan `_tasks/plans/2026-11-30_host-approval.md`. Implement P1 host approval:
  - `internal/db/migrations/00074_host_approval.sql`: +`approval_state` trên
    bookings, +3 cột event_types, recreate `idx_bookings_no_double` trừ
    declined/expired (partial index — pending giữ exact-start dedup).
  - `internal/booking`: `ApprovalPending` param, `SetApproval(hostID,id,state)`
    host-scoped + chỉ từ pending, hostBusy/count phân biệt pending theo
    `pending_blocks_slot`; test mới `approval_test.go` (9 test, PASS).
  - `internal/handler`: create → pending response `approval_required`,
    `POST /v1/bookings/{id}/approve|decline`, event_type CRUD đọc/ghi 3 cột,
    slots + duplicate cập nhật.
  - `internal/worker`: sweep expiry theo `request_expiry_minutes` → expired +
    mail + webhook.
  - `internal/mailer` + `html.go` + `en.json`: pending/declined/expired email.
  - `webhook_handler.go`: +4 events `booking.pending|approved|declined|expired`.
  Verify: `go build ./...` OK (frontend stub), `go vet` handler+server OK,
  `go test` booking/mailer/worker/handler PASS (handler 49.7s). Còn mở: Docker
  image trên Instabox + luồng thật; UI admin chưa có field (dùng API).
- 2026-11-30 (P3a frequency limits, commit e195ff9):
  - `internal/db/migrations/00077_frequency_limits.sql`: +`limit_per_day`/
    `week`/`month`/`year` (NULL = không giới hạn) + `limit_per_member` trên
    event_types.
  - `internal/booking/booking.go`: `FrequencyLimits`, `CappedWindow`,
    `Windows(t)` (day=UTC date, week=ISO Monday→+7d, month, year),
    `ErrFrequencyLimitReached`, `CreateParams.Limits`.
  - `internal/booking/service.go`: `memberOverLimit` (đếm qua booking_hosts
    trên MỌI event type), RR/fixed lọc host chạm cap, ET-level check trong tx;
    pending chỉ đếm khi `pending_blocks_slot=1`, cancelled/declined/expired
    giải phóng quota.
  - `internal/handler`: `bookableEventType.Limits` + loadBookableEventType,
    cả 2 path Create (REST + createBookingForSlug/MCP/assistant) truyền
    `et.Limits`; 422 `err_frequency_limit` ở REST/assistant/MCP;
    `filterSlotsByLimits` trong slots_handler ẩn slot cửa sổ đủ quota;
    event_type create/patch/duplicate đọc/ghi 5 cột; test coverage list cập nhật.
  - `internal/booking/limits_test.go`: 9 test (day/week/month/year cap, boundary,
    cancel/decline release, pending blocking, per-member cross-ET, RR skip capped
    host, zero-limit, ET-cap không theo người).
  - UI: block "Booking frequency limits" trong tab Scheduling của event-type
    editor (en+fr keys, `api.ts` EventType fields).
  Verify: `go test` booking (9 test mới) + handler (full, 49.5s) xanh; vet OK;
  vite build OK. Docker Instabox thật (container agycal-lim, port 3005):
  setup → seed availability 7 ngày → ET `limit_per_day=1` (echo đủ field) →
  POST bookings 2026-12-07T10:00 **201** → cùng ngày 14:00 **422**
  `err_frequency_limit` → 2026-12-08 **201**; GET slots ngày cạn quota `[]`.
- 2026-11-30 (P5 SMS — follow-up `sms_phone`, chưa commit):
  - Commit `c84d381` đã port lõi SMS (migration 00079, `internal/sms` +
    providers, worker `sms.send` + daily segment cap, settings + UI).
  - Follow-up: request JSON thêm `sms_phone` (delivery-only; `phone` giữ vai
    trò chọn location gọi điện); validate `sms_phone` (≤40, `validPhone`),
    fallback `sms_phone || phone` khi ghi `booking_attendees.phone`.
  - `PublicEventType` + `BookPage` expose `sms_opt_in` (= sms_confirmation OR
    sms_reminders); book.html + embed.js render ô SĐT SMS optional **chỉ khi
    không có ô phone** (số phone-call đã tự làm contact SMS qua fallback).
  - i18n: key `sms_phone_number` thêm vào 12 locale (draft, chưa review native —
    đúng trạng thái chung của các locale non-en).
  - MCP/assistant không thu phone → attendee.phone rỗng → job SMS no-op "no
    valid phone" (đã log trong sms_log), đúng thiết kế.
  Verify local: `go build ./...` OK, `go vet` handler+booking+i18n OK,
  `go test` handler 50.2s / booking / worker 2.8s / i18n / sms xanh,
  `node tools/check-layout.mjs` PASS.
  - Verify thật Instabox (image `agycal:test`, container `agycal-sms`:3007,
    code ở commit e06c5ff, webhook provider → python receiver trên docker0):
    setup → availability → ET sms flags (`sms_opt_in: true` trong public
    payload) → booking `sms_phone=+8490...` **201** → webhook nhận
    `{kind:"confirmation", to:"+8490..."}` → `sms_log` status `sent`; job
    reminder `sms.send` pending đúng 24h trước slot; `daily_limit=1` →
    booking kế **skipped** `daily segment limit reached`; ET phone_outbound
    book chỉ với `phone` → SMS gửi đúng số phone (fallback); `sms_phone`
    sai format → **400** `invalid telephone number`.
- 2026-11-30 (P6 notes, commit 30aaf63):
  - `00080_host_notes.sql`: `bookings.guest_note` + `host_note`.
  - `POST /v1/bookings` `note`→guest_note (≤4000); `PATCH
    /v1/bookings/{id}/note` host-scoped (mọi `booking_hosts` member) →
    host_note; `toBookingJSON` không emit host_note — chỉ ListBookings +
    PATCH response → không thể lộ qua public GET/manage/MCP.
  - Assistant tool `book` + MCP `create_booking` nhận `note` qua
    `createBookingForSlug` (tham số chung, không tách logic).
  - book.html + embed.js: textarea optional `guest_note_label` ×12 locale;
    manage.html echo guest_note cho booker; admin `bookings/+page.svelte`
    hiển thị guest_note + editor host_note (en+fr keys).
  - Bẫy: `Service.Create` trả struct thiếu `GuestNote` → response create
    mất note dù DB đúng; verify Instabox bắt được, đã vá.
  - Verify: go test booking 7.1s + handler 53.6s + worker + i18n xanh;
    svelte-check 0 lỗi; vite build OK. Instabox (`agycal-notes`:3008):
    guest_note đi qua create/list/public GET/manage; host_note chỉ authed;
    PATCH no-auth 401, >4000 → 400, "" → xoá.
  - Hạn chế v1: email/webhook không mang note (đúng plan).
- 2026-11-30 (P7 troubleshooter, commit 5a233bf):
  - `internal/handler/troubleshoot.go` + route `GET
    /v1/event-types/{slug}/troubleshoot` (RequireAuth; scope = owner/host/
    admin/watcher — watcher clause thêm vào query của getEventTypeQuery).
  - Breakdown theo host: weekly_rules khớp thứ, override ngày,
    work_windows (ResolveDayWindows), busy gắn source booking/calendar/
    resource; limits used/cap theo window (per-member → used_per_host);
    min_notice blocks_date; slots qua computeSlots chung.
  - Tab Troubleshoot trong ET editor: date input + render dl; en+fr keys
    `eventTypeEditor.troubleshoot.*`; `localeTag()` là function không phải
    store (bẫy `$localeTag` → svelte-check error, đã sửa).
  - Verify: 7 test mới xanh, full handler 52.0s; svelte-check 0; Instabox
    `agycal-ts`:3009 — đủ case xanh (chi tiết ở plan §5).
- 2026-11-30 (P8 vi.json, chưa commit):
  - `internal/i18n/locales/vi.json` mới: dịch tay đủ 191 key từ en.json
    (draft chưa review người bản xứ — đúng trạng thái chung của mọi locale
    non-en, xem CLAUDE.md i18n note).
  - Bẫy CLDR: month_short của vi phải là "Tháng 1..Tháng 12" (Intl vi), không
    phải "thg N" — `TestDateTablesMatchCLDR` bắt được ngay lần chạy đầu.
    dow "Th 2..Th 7" + "CN"; `clock_format: 24h`; `date_format` "%[1]s,
    %[2]d %[3]s, %[4]d".
  - Không sửa code: init() glob `locales/*.json`, switcher lấy tên từ
    `display.Self.Name` (hiển thị "Tiếng Việt"), matcher nhận vi từ
    Accept-Language.
  - Verify: `go test ./internal/i18n` 0.67s (same-keys + printf parity +
    CLDR) + handler full 56.7s xanh; runtime thật: binary local :3011,
    setup + ET + rule → `GET /book/vi-demo?lang=vi` ra tiếng Việt
    (Xác nhận đặt lịch/Họ tên/Gặp trực tiếp/30 phút/Tháng N/Tiếng Việt
    trong switcher); `Accept-Language: vi-VN` → vi; không header → en;
    gate layout PASS (978 file).
