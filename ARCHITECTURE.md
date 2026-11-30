# Architecture — agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


Cách code trong repo này được chia tầng, code mới đặt ở đâu, và những ranh giới
không được vượt. Đọc file này trước khi tạo file mới.

> **Trạng thái: STUB — chưa có code.** Stack, dạng sản phẩm và backend lưu trữ
> của agycal chưa chốt (xem "Còn mở" trong
> [`docs/DECISIONS.md`](docs/DECISIONS.md)). File này sẽ mô tả code thật sau khi
> quyết định được duyệt; đến lúc đó nó phải mô tả đúng code đang có — chỗ nào
> lệch với code là lỗi tài liệu, sửa cùng commit với code.

Tài liệu liên quan: [`AGENTS.md`](AGENTS.md) (luật làm việc),
[`AGENTS-DEV.md`](AGENTS-DEV.md) (quy trình, lệnh chạy),
[`docs/DECISIONS.md`](docs/DECISIONS.md) (quyết định + việc còn mở).

## 1. Ranh giới đã chốt (áp dụng kể cả trước khi có code)

- **Một writer cho mỗi bảng/domain** — đọc chéo được, ghi chéo không.
- **Scope bắt buộc** trong mọi truy vấn dữ liệu (tenant/tài khoản người dùng);
  mọi ghi phải kiểm quyền sở hữu phía server.
- **Không nhét logic nghiệp vụ vào route/UI** — layer nào làm việc layer đó.
- **UTC** cho mọi mốc thời gian lưu và so sánh.
- **Không secret trong code/repo** — cấu hình bí mật qua env, fail closed khi
  thiếu cấu hình bắt buộc.

## 2. Layer map

*Chưa định nghĩa — chờ quyết định stack. Khi chốt, vẽ luồng dữ liệu chính
(nhận mail → xử lý → lưu trữ → giao diện/tác vụ) ở đây cùng module sở hữu từng
đoạn.*
