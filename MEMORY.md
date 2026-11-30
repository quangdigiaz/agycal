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
| Port P1: host approval | 🟡 | Code + unit test xong; chờ Docker verify |

## 3. Việc kế tiếp

1. **Đang làm — P1 host approval** (`_tasks/plans/2026-11-30_host-approval.md`):
   migration 00074 + `bookings.approval_state` (none/pending/approved/declined/
   expired) + event_types 3 cột; approve/decline API; pending giữ chỗ theo
   `pending_blocks_slot`; worker expiry sweep; email + 4 webhook events.
   Còn: build image trên Instabox + test luồng thật qua REST, UI admin chưa có
   field cho 3 cột (API hoạt động), approval trên paid event type đang bị bỏ qua
   (payment path thắng — đã ghi trong code).
2. Sau P1: resources/rooms (P2) → limits/rules sâu hơn (P3) → `vi.json` cuối (D8).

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
