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

- 2026-11-30 (vbsec RE-SCAN, Devin, không code): quét lại toàn repo sau khi push
  `74dacae`. Kết quả: **WARN** (xem `vbsec-reports/scan-2026-11-30-195845.md`,
  validator pass). 29 finding cũ verify là đã vá đúng; phát hiện 40 finding sót/
  mới: **7 HIGH** (microsoft `mail` unverified; oauth state session-binding
  bypass qua API-key; api_keys sống sót sau reset; cancel booking đã-qua vẫn
  refund; troubleshoot bypass bằng cách add victim làm host ET mình; slots
  `from=0001` CPU DoS; MCP confirm token self-answerable + reason→email),
  **14 MEDIUM** (troubleshoot work_windows leak; archive secondary host;
  reschedule ended booking; claim→approval parity; public GET booking IDOR;
  late-payment-cancelled; stripe price snapshot; livekit recording race +
  stop-fail; twilio legacy plaintext không blank; sms no per-recipient cooldown;
  mcp marker forgeable + unmarked fields; mcp get_event_type private ET),
  **19 LOW**. Next: plan fix vòng 2 trước khi deploy public.
- 2026-11-30 (vbsec remediation DONE — Devin, đã commit): 29 finding → 14 commit
  trên master (`82d5c95` MCP boundary+confirm gate; `9a15a2a` OAuth state
  nonce+TTL+session binding + zoom rate limit, migration 00082; `fad584f`
  revoke OAuth grants mọi đường reset password; `2443b1e` ICS linear unfold +
  CRLF sanitize + HideManageLink; `914de52` twilio token encrypted 00083 +
  sms webhook safe transport; `68e3681` revalidate capacity reschedule/approve +
  ErrBookingEnded claim guard + 409 mapping; `8d77766` host_note viewer-scope +
  troubleshooter gating + stripe webhook gate + amount/currency/session check;
  `37b75bf` invite token log redaction; `3a386d6` webhook cap 50/user;
  `4b26685` Cache-Control no-store RequireAuth; `424590a` destination cooldown
  magic-link/reset 3/min+10/h; `51702e7` test sót invite+sms; `34e423c` batch
  LOW: uid rand error, livekit promote-before-demote, DeleteUser tx,
  paid-conversion guard; `fe3ea34` gofmt pass). Workflow: 2 wave × 5 sub-agent
  file-disjoint, agent code+test không commit; parent review diff, vá mapping
  409 còn thiếu, commit theo task. Verify cuối: build+vet exit 0; handler
  53.9s / booking 7.1s / server 0.9s / webhook 2.7s xanh; `git diff --check`
  sạch. **Chưa push. Còn mở: rerun vbs-scan-security để xác nhận PASS.**
  Deviation: password-reset revoke xoá `oauth_access_tokens` (refresh_hash là
  column, không có bảng riêng); limiter email là process-local trong handler
  (server rateLimiter private, không import ngược được); stripe confirmation
  đối chiếu giá/currency với ET hiện tại (chưa snapshot giá checkout);
  challenge MCP có không expiry/single-use, không thay thế phê duyệt độc lập.

- 2026-11-30 (MCP security, Devin, không commit): sửa `mcp.go`,
  `mcp_test.go`, `mcp_oauth_authorize.go`: đánh dấu untrusted ở MCP-only,
  instructions khi initialize; chặn cancel với reason ≥40 byte trùng verbatim
  guest_note/notes bằng challenge HMAC bind booking+reason; kiểm quyền target trước
  challenge, fail closed khi thiếu signing key. Consent nêu notes/transcripts,
  write actions, notifications/refunds. Test qua MCP in-memory transport thật.
  Lưu ý: challenge hai lượt KHÔNG chứng minh người dùng độc lập đã duyệt;
  không có expiry/single-use và không dò transcript theo phạm vi task đã duyệt.
  Attendees hiện không được `toBookingJSON` populate nên MCP không emit tên;
  helper vẫn bọc Name nếu DTO có attendees. Mở rộng bọc Description trong
  list_event_types để tránh cùng nội dung đi qua đường list mà không có marker.
  Verify: `go build ./... && go vet ./...` exit 0; full handler
  `go test ./internal/handler -count=1` PASS 56.755s; lần full `-v` cuối PASS
  63.033s: 552 test chính + 212 subtest, 0 fail/skip; regression 2 test chính
  (8 subtest) PASS 1.035s; gate layout PASS (988 file/21 markdown/30 link).
  Test-first bị chặn lần đầu bởi thay đổi caldav song song đang chưa compile;
  fixture mới đã sửa số phone/email trước khi regression xanh. Không có log
  red chứng minh riêng lỗ hổng trên baseline chưa vá.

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
- 2026-11-30 (vbsec security scan, KHÔNG commit):
  - Chạy skill vbs-scan-security LARGE mode: 14 chunk (13 lát dọc + 1
    cross-cutting) qua sub-agent, 0 chunk failed.
  - Verdict: **FAIL** — 29 findings (1 CRITICAL mcp.go LLM-PROMPT-INJECTION;
    5 HIGH: invite-token log, password-reset không giết MCP OAuth token,
    OAuth state CSRF calendar+zoom, ICS unfold O(n²), MCP excessive-agency;
    13 MEDIUM; 10 LOW). Full report: `vbsec-reports/scan-2026-11-30-173653.md`
    (đã gitignore `vbsec-reports/` + `.vbsec-tmp/`).
  - 2 finding chạm code do mình port: host_note lộ cho watchers qua
    enrichBookings (P6), troubleshooter lộ busy cá nhân cho watcher (P7).
  - Chưa sửa gì (không bật --auto-fix); chờ anh duyệt hướng fix.
- 2026-11-30 (vbsec fix: OAuth state CSRF calendar+zoom, KHÔNG commit):
  - State mới: `provider|userID|nonce|issuedAt` (sep `\x1f`) vẫn qua
    EncryptState cũ — chữ ký interface calendar.Provider KHÔNG đổi (khỏi
    đụng microsoft/caldav/test stub); handler tự compose payload.
  - Bảng mới `oauth_states` (migration 00082 — 81 đã bị WIP sms_twilio
    chiếm): nonce PK + user_id + session_id + provider; callback
    `DELETE ... RETURNING` = single-use atomic. TTL 10 phút check trên
    issuedAt (encrypted → không forge được).
  - `checkOAuthSession`: callback có session cookie hợp lệ KHÁC session
    đã mint → reject; không cookie → vẫn cho qua (nonce là bearer
    capability, giữ cookie-less flow). Tradeoff đã ghi trong comment.
  - Zoom callback thêm `RateLimit(30, time.Minute)`; route vẫn public.
  - Legacy 2-field state fail closed qua parseOAuthState (len!=4).
  - File: migrations/00082_oauth_states.sql (mới), handler/oauth_state.go
    (mới), handler/calendar.go, handler/zoom_connect.go, server.go,
    handler/oauth_state_test.go (mới, 4 test).
  - Verify: `go build ./...` xanh; `go test ./internal/handler
    ./internal/gcal ./internal/zoom` xanh (60.5s/6.0s/0.9s); 4 test mới
    PASS (SingleUse/Expired/LegacyRejected/WrongUser).
  - Lưu ý tree đang có WIP người khác (caldav ICS bound, mcp untrusted
    wrap, sms_twilio) — ics_test.go có 1 constant overflow vet lỗi
    sẵn có, không phải của lượt này.
- 2026-11-30 (vbsec round-2: 16 task → 11 commit fix(security), chưa push):
  - Scan lại (subagent, 14 chunk): 29 finding cũ verify đã vá; nhưng săn sâu
    hơn ra 40 finding mới/sót → report `vbsec-reports/scan-2026-11-30-195845.md`,
    verdict WARN (0 CRIT, 7 HIGH, 14 MED, 19 LOW). Plan:
    `_tasks/plans/2026-11-30_vbsec-fixes-round2.md` — anh duyệt 20:xx.
  - Triển khai subagent-driven, wave nhỏ (4-7 agent/lần) tránh OOM MSYS.
    Commit trên master theo task (1d81825..2374d0c):
    T1+T2 microsoft oid+tid + oauth_link cookie · T3 revoke api_keys +
    reauth-mint · T4+T10 lifecycle guards + public DTO + manage no-store ·
    T5 troubleshooter self/admin disclosure + host-add gate · T6 slots clamp
    [today, min(max_future_days,366)] + ctx · T7+T16 mcp wrapUntrusted +
    single-use challenge không trả model + is_public parity + refresh 90d ·
    T8 stripe snapshot (00086) + late-payment refund + paid conversion
    server-verified · T9 livekit per-room lock recording+handoff · T11
    archive secondary-host guard (tx) · T12 sms sweep 00090 + per-recipient
    cooldown + error truncate · T13 email_from CRLF + resend safe transport
    + test/invite limiter · T14+T15 limiter setup/oauth/invites +
    frame-ancestors self + panic type-only + caldav creds/u.Redacted +
    CLI secret env/stdin.
  - Migration mới: 00084, 00085, 00086, 00090 (sms sweep dời 85→90 do
    conflict với oauth_link_cookie).
  - Sót agent vá tay: api_test.go/manage_test.go fixture ngày tương lai
    (futureStamp/nextMonday); troubleshoot test thiếu IsAdmin; invite_delivery
    giữ trong public DTO; archive test mới.
  - Verify: build+vet sạch; `go test ./internal/...` xanh toàn bộ trừ 2 lỗi
    môi trường Windows không liên quan: keyvault secret_test check chmod
    0600 (no-op trên Windows, lỗi sẵn có), llm build bị lock file temp.
  - Còn mở: chưa push; chưa rescan vbs lần 3 (chờ anh duyệt).
