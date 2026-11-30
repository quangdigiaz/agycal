# agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


**agycal** — dự án agent xử lý mail (tên làm việc). Repo này **là** workspace:
luật, trạng thái, sổ tay, research, plan và nhật ký đều nằm trong repo và được
commit cùng nhau.

> **Trạng thái**: mới khởi tạo khung workspace (2026-11-30). Chưa có code —
> stack và dạng sản phẩm đang chờ quyết định trong
> [`docs/DECISIONS.md`](docs/DECISIONS.md).

## Đọc đầu phiên (theo AGENTS.md §2)

1. [`AGENTS.md`](AGENTS.md) — luật duy nhất.
2. [`OWNER-PROFILE.md`](OWNER-PROFILE.md) — người dùng, xưng hô, văn phong.
3. [`WORKSPACE-STATUS.md`](WORKSPACE-STATUS.md) — tiêu điểm hiện tại.
4. [`MEMORY.md`](MEMORY.md) — sổ tay bàn giao của task đang mở.
5. [`docs/DECISIONS.md`](docs/DECISIONS.md) — quyết định đã chốt / còn mở.

## Gate

```
node tools/check-layout.mjs
```

Kiểm cấu trúc workspace, link markdown và dòng tác giả file — phải `PASS` trước
khi báo xong một thay đổi tài liệu.
