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
| Code / fork Calnode | ⬜ | Chờ D6–D8 |

## 3. Việc kế tiếp

1. Anh Quang trả lời 3 mục mở trong `docs/DECISIONS.md`: remote GitHub (D6),
   cách fork & quan hệ upstream (D7), thứ tự port + i18n (D8).
2. Sau khi chốt D7: nhập code Calnode vào repo.
3. Sau đó mỗi tính năng port: research spec hành vi từ docs + chạy thử calrs
   (KHÔNG đọc/copy `src/` calrs để chép — D4) → plan → code → verify.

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
