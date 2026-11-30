# Decisions — agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


Một nguồn duy nhất cho các quyết định đã chốt và các quyết định **còn mở**.
Quy tắc: quyết định đã chốt thì không tranh luận lại; muốn đổi thì thêm dòng mới
với ngày và lý do, đánh dấu dòng cũ là `superseded`.

## Đã chốt

| ID | Ngày | Quyết định | Lý do |
|---|---|---|---|
| D0a | 2026-11-30 | Repo (khởi tạo tên `agymail`) là dự án riêng, tách khỏi `agymem`; kế thừa **quy tắc/văn phong** của workspace agymem (tài liệu tiếng Việt, research → plan → code → verify, một bộ luật duy nhất). Không mang code agymem sang. | Anh Quang yêu cầu khởi tạo dự án mới "cấu trúc tương tự agymem". |
| D0b | 2026-11-30 | **Repo là workspace root** (một tầng). Luật, trạng thái, sổ tay (`AGENTS.md`, `OWNER-PROFILE.md`, `WORKSPACE-STATUS.md`, `MEMORY.md`, `project-tracker.yaml`) và `_tasks/` (research/plans/playbooks/memory/archive/templates) nằm **trong repo và được commit**. Chỉ có **một** `AGENTS.md` duy nhất — không luật riêng hay memory riêng cho từng agent. | Kế thừa D0d của agymem: một nơi sạch duy nhất, agent nào vào cũng đọc đúng một bộ luật và một cuốn sổ. |
| D0c | 2026-11-30 | Repo ở local `C:\Claude\Projects\agycal` (đổi tên từ `agymail` theo D6), `git init` xong; **chưa tạo remote GitHub** — chờ anh Quang quyết tên remote/visibility. | Anh Quang chưa yêu cầu tạo remote; hướng tới private (theo tiền lệ agymem) nhưng chưa chốt. |
| D1 | 2026-11-30 | **agycal là hệ thống booking/scheduling — fork [Calnode](https://github.com/Calnode/calnode) (Apache-2.0, Go + SQLite)**, bổ sung các tính năng nghiệp vụ mà calrs có (phòng/ghế resources, host approval, buffer, giới hạn ca...) để phục vụ Spa/Nha khoa/Agency. Chỉ nuôi **một** hệ thống. | Anh Quang chọn lựa chọn A (Calnode): license Apache-2.0 cho phép đóng gói thương hiệu & bán SaaS giữ kín code; sẵn Stripe thu cọc, GTM/GA4 dataLayer, MCP, round-robin, embed, 88 API + webhook. |
| D2 | 2026-11-30 | **Stack theo Calnode**: Go single binary + SQLite, deploy bằng 1 container Docker trên VPS. | Theo codebase upstream đã chọn; không chốt lại. |
| D3 | 2026-11-30 | **Lưu trữ = SQLite của Calnode** (backup Litestream lên R2 nếu cần). Mô hình dữ liệu bổ sung (resources, approval...) sẽ chốt trong plan từng tính năng. | Kế thừa upstream, tránh migration riêng gây đụng khi update. |
| D4 | 2026-11-30 | **Port tính năng từ calrs chỉ bằng clean-room reimplementation**: đọc docs + chạy thử calrs để viết spec hành vi trong `_tasks/research/`, sau đó code Go mới trên nền Calnode từ spec. **Cấm** copy code calrs, cấm dùng công cụ reverse-engineer/decompile (vd `morluto/rea`) để phục hồi code calrs mang sang — code phục hồi từ binary AGPL vẫn là derivative work AGPL, sẽ nhiễm license cho toàn repo. | calrs là AGPL-3.0; mục tiêu chọn Calnode là giữ quyền đóng gói thương mại — copy/decompile code AGPL phá vỡ đúng lý do đó. Ý tưởng nghiệp vụ không có bản quyền, spec hành vi là đường hợp pháp. |
| D5 | 2026-11-30 | **Đổi tên repo `agymail` → `agycal`** (supersede tên khởi tạo trong D0a/D0c). | "mail" sai scope — sản phẩm là calendar/booking; `agycal` khớp convention `agy*` (agymem, agyrad). Anh Quang chọn 2026-11-30. |

| D6 | 2026-11-30 | **Repo GitHub `quangdigiaz/agycal` — PUBLIC, license Apache-2.0** (file `LICENSE` đã đổi MIT → Apache-2.0). | Anh Quang: "open đi, giấy phép Apache-2.0" — khớp license upstream Calnode, tránh lệch license khi giữ quan hệ upstream. |
| D7 | 2026-11-30 | **Fork Calnode bằng clone giữ nguyên lịch sử git**, giữ remote `upstream` để pull update; đổi tên project/dịch vụ theo cách không phá đường pull (giống cách agymem xử lý D7/D8 — có gate định danh nếu cần). | Anh Quang chọn "dễ pull update" thay vì tách độc lập. |
| D8 | 2026-11-30 | **Thứ tự làm**: nhập Calnode → chạy/test kỹ toàn bộ tính năng trong Docker → port tính năng calrs (clean-room, D4) → **tiếng Việt `vi.json` làm cuối cùng**. | Anh Quang chọn 2026-11-30: code hết, test kỹ trên Docker, rồi mới làm tiếng Việt. |

| D9 | 2026-11-30 | **Môi trường test = Instabox** (dev box Linux qua SSH `ssh.instabox.sh:2222`, thư mục `/data/home`, nối với Orca). Verify đầu tiên của Phase 2 là `docker run hello-world` trong box — nếu Instabox không cho chạy Docker (container lồng container) thì fallback sang VPS Linux, báo anh trước. Token SSH **không** đi qua chat/repo — anh tự nhập ở phía Instabox/Orca. | Anh Quang chọn 2026-11-30 ("đã điền instabox" trong SETUP-INFO.md). |

## Còn mở (KHÔNG tự chọn — phải hỏi anh Quang)

| ID | Câu hỏi |
|---|---|
| D10 | Các mục còn trống trong `docs/SETUP-INFO.md` (domain test/prod, DNS, SMTP provider, tích hợp cần bật) — anh điền nốt khi rảnh; không chặn Phase 2 (import + test Docker chưa cần chúng). |
