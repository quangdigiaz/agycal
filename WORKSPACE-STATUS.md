# Workspace Status — agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


> Trạng thái mới nhất ở trên cùng. Đọc file này sau `OWNER-PROFILE.md`, trước
> `MEMORY.md`.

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
