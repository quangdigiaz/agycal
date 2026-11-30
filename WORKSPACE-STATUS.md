# Workspace Status — agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


> Trạng thái mới nhất ở trên cùng. Đọc file này sau `OWNER-PROFILE.md`, trước
> `MEMORY.md`.

**2026-11-30 (vbsec remediation — Devin, ĐÃ COMMIT 14 commit):** fix toàn bộ
29 finding theo plan `_tasks/plans/2026-11-30_vbsec-fixes.md`, chia 2 wave
sub-agent + review/commit tay. Commits `82d5c95..fe3ea34` trên master, chưa push.
Verify: `go build ./...` + `go vet ./...` exit 0; `go test` handler 53.9s,
booking 7.1s, server 0.9s, webhook 2.7s — tất cả xanh; `git diff --check` sạch;
gofmt pass cuối đã commit riêng. **Còn mở: chạy lại vbs-scan-security để xác
nhận verdict PASS** + push (chờ anh duyệt).

**2026-11-30 (MCP security — Devin, chưa commit):** đã thêm MCP untrusted-data
boundary, confirmation challenge cho cancel có reason sao chép từ guest_note/notes,
và consent công khai notes/transcripts + side effects. Build/vet exit 0,
full handler PASS 63.033s (552 test chính + 212 subtest, 0 fail/skip),
regression 2 test chính + 8 subtest PASS 1.035s,
gate layout PASS. Challenge hai lượt không thay thế phê duyệt độc lập từ người dùng.

**2026-11-30 (đêm — P8 vi.json DONE, verify thật server local):**
`internal/i18n/locales/vi.json` mới, đủ 191 key khớp en.json (guard
same-keys + printf-verb parity xanh), bảng ngày/tháng/clock khớp CLDR qua
`TestDateTablesMatchCLDR` (dow "Th 2..CN", month "Tháng 1..12",
`clock_format: 24h`, `date_format` "%[1]s, %[2]d %[3]s, %[4]d"). Không đụng
code — loader glob `locales/*.json`, switcher lấy tên từ CLDR ("Tiếng
Việt"). Verify thật: build binary, chạy local :3011, `POST /v1/setup` →
tạo ET + rule → `GET /book/vi-demo?lang=vi` trả tiếng Việt (Confirm/Họ
tên/Gặp trực tiếp/30 phút/Tháng N/switcher); `Accept-Language: vi-VN` cũng
resolve vi; không header → en. `go test ./internal/i18n` 0.67s + handler
56.7s xanh; gate layout PASS. **P8 đóng — hết chuỗi port D8.** Còn mở:
commit + push 6 commit đang ahead origin (chờ anh duyệt); container
`agycal-notes`:3008 + `agycal-ts`:3009 còn chạy trên box.

**2026-11-30 (đêm — P7 availability troubleshooter DONE, verify thật trên
Instabox):** commit `5a233bf`. `GET /v1/event-types/{slug}/troubleshoot?date`
(RequireAuth, owner/host/admin/watcher) giải thích một ngày theo nguồn:
weekly_rules + override + work_windows (ResolveDayWindows) + busy gắn
`source` booking/calendar/resource + `limits` used/cap + `min_notice
blocks_date` + `slots` qua computeSlots. Tab "Troubleshoot" mới cuối editor
(en+fr), lazy-load. Verify Instabox (`agycal-ts`:3009): rules/slots đúng;
booking → busy source booking + limits used=1/2; day_off → work_windows +
slots rỗng; blocks_date false ở +7d true ở +1d; no-auth 401, thiếu date 400.
**P7 đóng.** Còn mở: P8 `vi.json` (cuối, D8).

**2026-11-30 (đêm — P6 host-only notes DONE, verify thật trên Instabox):**
commit `30aaf63`. Migration 00080 `bookings.guest_note` + `host_note`.
`POST /v1/bookings` nhận `note` → guest_note (≤4000); `PATCH
/v1/bookings/{id}/note` host-scoped → host_note, `toBookingJSON` không bao
giờ emit host_note (chỉ ListBookings + PATCH response). Assistant + MCP nhận
`note`; book.html + embed.js textarea `guest_note_label` ×12 locale; manage
page echo guest_note; admin expanded booking hiển thị guest_note + editor
host_note (en+fr). Verify Instabox (`agycal-notes`:3008): tất cả check xanh,
kể cả không-lộ host_note qua public GET/manage/PATCH no-auth 401, >4000 →
400; bắt được bug `Create` trả struct thiếu GuestNote → đã vá. **P6 đóng.**
Còn mở: P7 troubleshooter / P8 `vi.json` (D8).

**2026-11-30 (đêm — P5 SMS DONE, verify thật trên Instabox):** commits
`c84d381` + `e06c5ff`. Migration 00079, `internal/sms` (log/webhook/twilio,
billed-segment), job `sms.send` + `sms_log` + daily segment cap, settings
`/v1/settings/sms`, UI ET editor. Follow-up `sms_phone`: tách khỏi `phone`
(phone = chọn location gọi điện; sms_phone = delivery-only, fallback phone),
`sms_opt_in` trong public payload + BookPage, ô SĐT SMS optional ở
book.html + embed.js, key `sms_phone_number` ×12 locale. Docker verify thật
(`agycal-sms`:3007): book `sms_phone` → webhook nhận confirmation `sent`;
reminder job pending đúng 24h; `daily_limit` cạn → `skipped`; ET
phone_outbound chỉ nhập `phone` → SMS đi theo phone; `sms_phone` xấu → 400.
**P5 đóng.** Còn mở: P6 host-only notes / P7 troubleshooter / P8 `vi.json` (D8).

**2026-11-30 (đêm — P5 SMS đã code xong, chưa verify Instabox):** commit
`c84d381` port SMS confirmations/reminders (migration 00079, `internal/sms`
provider log/webhook/twilio, job `sms.send` + `sms_log` + daily segment cap,
settings `/v1/settings/sms`, UI ET editor). Follow-up chưa commit: `sms_phone`
tách khỏi `phone` (phone chọn location gọi điện, sms_phone chỉ để gửi tin);
fallback dùng `phone` khi `sms_phone` trống; public payload thêm `sms_opt_in`;
book.html + embed.js render ô "SĐT nhận SMS" (chỉ khi chưa có ô phone); i18n
`sms_phone_number` ×12 locale. Verify local: `go build`+`vet` OK, `go test`
handler 50.2s + booking + worker 2.8s + i18n + sms xanh, gate layout PASS.
**Còn mở:** build image + verify thật Instabox (webhook provider → receiver);
sau đó P6 host-only notes / P7 troubleshooter / P8 `vi.json` (D8).

**2026-11-30 (đêm — P3b watcher teams DONE + README viết lại, verify thật trên
Instabox):** migration 00078 `event_type_watchers`. Watcher thấy booking của ET
trong `GET /v1/bookings` (predicate `ViewerID` mở rộng), nhận mail kiểu host
(không ICS) khi booking tạo/pending — bỏ qua watcher đã là host để tránh gửi
kép. `POST /v1/bookings/{id}/claim`: watcher nhận ghế host; `watcher_ids` trên
ET create/patch/response + duplicate copy; UI admin block "Watchers" tab Hosts
(en+fr). Unit test `watchers_test.go` xanh; full suite booking 6.1s + handler
50.2s xanh; vite build OK. Docker verify thật (`agycal-watch`:3006, commit
`9a5ae97`): ET watcher_ids echo → book 201 → watcher key list thấy booking →
claim 200 → claim lại 409 → host claim 403. **P3 đóng trọn.** Còn mở: P5 SMS /
P6 host-only notes / P7 troubleshooter / P8 `vi.json` (D8).

**2026-11-30 (khuya — P3a frequency limits DONE, verify thật trên Instabox):**
port theo `_tasks/plans/2026-11-30_frequency-limits.md`. Migration 00077:
`event_types.limit_per_day/week/month/year` (NULL = không giới hạn) +
`limit_per_member`. Check chạy TRONG tx `Create` (race-safe); per-member đếm
booking của host trên MỌI event type qua `booking_hosts`, RR bỏ qua host đã
chạm cap; lỗi riêng `ErrFrequencyLimitReached` → HTTP 422 `err_frequency_limit`
(REST + assistant + MCP). Slots endpoint ẩn slot trong cửa sổ đã đủ quota.
Event-type CRUD + duplicate đọc/ghi 5 cột; UI admin: block "Booking frequency
limits" trong tab Scheduling (en+fr). 9 test mới `limits_test.go` xanh;
`go build`/`vet`/`test` booking+handler xanh. Docker verify thật trên Instabox
(commit `e195ff9`, container `agycal-lim` port 3005): ET `limit_per_day=1` →
booking 201 → booking thứ 2 cùng ngày 422 `err_frequency_limit` → ngày hôm
sau 201; slots ngày cạn quota trả `[]`. **Còn mở:** P3b watcher teams;
`vi.json` cuối (D8).

**2026-11-30 (khuya — P2 resources/rooms DONE, verify thật trên Instabox):**
port tính năng thứ hai theo `_tasks/plans/2026-11-30_resources.md`. Migration
00076 (`resources`, `event_type_resources`, `booking_resources`); claim resource
trong cùng tx `Create` → pool cạn trả `ErrDoubleBooked`; slots chặn khi TOÀN pool
hết chỗ (capacity + multi-resource); CRUD `/v1/resources` owner-scoped;
`resource_ids` trên event type (reject resource không sở hữu → 400). 7 unit test
xanh + Docker verify thật (commit `0030315`): conflict resource-thuần → 409,
bump capacity → 201, slots `[]` khi pool cạn, release sau cancel → 201.
**Còn mở:** UI admin chưa có màn resources (API đủ); tiếp theo P3 limits/rules.

**2026-11-30 (khuya — P1 host approval đã code + unit test PASS):** port tính
năng đầu tiên theo plan `_tasks/plans/2026-11-30_host-approval.md` (research:
`_tasks/research/2026-11-30_calrs-feature-gap.md`). Migration 00074 thêm
`bookings.approval_state` + 3 cột `event_types`; API `POST
/v1/bookings/{id}/approve|decline`; pending giữ chỗ theo `pending_blocks_slot`;
worker sweep expiry; email + 4 webhook events mới. `go build`, `go vet`, `go
test` (booking/mailer/worker/handler) đều xanh — 9 test approval mới.
**Còn mở:** build image trên Instabox + test luồng thật qua REST; UI admin
chưa có field cho 3 cột (dùng API); paid + approval để sau.

**2026-11-30 (muộn — chốt môi trường test):** D9 = **Instabox** (dev box Linux
qua SSH, `/data/home`); bước verify đầu Phase 2 là `docker run hello-world` trong
box, fail thì fallback Docker Desktop local. Token SSH không qua chat/repo. Repo public
`quangdigiaz/agycal` đã push commit `a96a7fb`. Còn mở: D10 các mục trống trong
`docs/SETUP-INFO.md` (không chặn). **Phase 2 đang chạy: Calnode đã CHẠY THẬT trong Docker trên Instabox (`calnode-test`, port 3000, `/admin/` HTTP 200). Bước kế: SSH tunnel để test booking flow từ trình duyệt.**

**2026-11-30 (tối — mở repo public):** anh Quang chốt repo GitHub
**`quangdigiaz/agycal` PUBLIC, Apache-2.0** (D6 — `LICENSE` đổi MIT → Apache-2.0);
fork Calnode bằng **clone giữ lịch sử, giữ upstream để pull update** (D7); thứ tự:
nhập code → test kỹ trong Docker → port tính năng calrs (clean-room) → **vi.json
cuối cùng** (D8). Còn mở duy nhất: D9 môi trường test ("instabox" chưa rõ — em đề
xuất Docker trên Instabox). Bước kế: tạo remote + push khung workspace.

**2026-11-30 (chiều — chốt hướng sản phẩm):** anh Quang chọn **A — fork
[Calnode](https://github.com/Calnode/calnode)** (Apache-2.0, Go + SQLite) làm hệ
thống booking duy nhất; repo đổi tên `agymail` → **`agycal`** (D5). Port tính năng
từ calrs chỉ bằng **clean-room reimplementation** — cấm copy/decompile code AGPL
(D4). Gate layout PASS sau rename.

**2026-11-30 (sáng — khởi tạo workspace):** repo được dựng theo đúng layout
workspace của `agymem` — một tầng, luật/trạng thái/sổ tay ở gốc, `_tasks/` chỉ chứa
research/plans/playbooks/memory/archive/templates, gate `tools/check-layout.mjs`.
