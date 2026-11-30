# MEMORY.md — sổ tay bàn giao: <TÊN TASK>

**Tác giả**: <tên agent ghi file> · **Cập nhật**: YYYY-MM-DD (mẫu)


**Task**: <tên task>
**Plan ref**: [`_tasks/plans/YYYY-MM-DD_topic/plan.md`](_tasks/plans/YYYY-MM-DD_topic/plan.md)
**Repo**: `/c/Claude/Projects/agycal` (repo = workspace root) · **Ngày tạo**: YYYY-MM-DD
**Vai trò**: lượt sau **đọc trước khi code**, **ghi lại sau khi xong**. Sổ tay này
KHÔNG phải tài liệu sản phẩm — nó là trí nhớ làm việc.

> Cách dùng: copy file này thành **`MEMORY.md` ở gốc repo**
> (`/c/Claude/Projects/agycal/MEMORY.md`), xoá các dòng `<...>`. Không đặt bản sao
> trong `_tasks/` hay ngoài repo — gốc repo là chỗ duy nhất agent tự đọc.
> Luật bắt buộc: [`AGENTS.md`](../../AGENTS.md) §1 (vị trí file) và §7 (nhật ký).

---

## 1. Đọc gì trước khi làm

| Cần gì | File |
|---|---|
| Kế hoạch thi công, thứ tự bước | <link plan> |
| Chi tiết từng phase | <link phase-NN> |
| Quyết định đã duyệt (bất biến) | `docs/DECISIONS.md` |
| Nguồn copy **nguyên văn** (nếu có demo/mockup) | <link> |

Luật copy: **chữ nào plan/demo đã chốt thì dùng nguyên văn**, không tự viết lại.

---

## 2. Trạng thái

<Bảng hạng mục ✅/🟡/❌ + ghi chú. Chỉ ghi cái code không tự nói được:
"màn X xong nhưng lệch demo ở chỗ nào", "mới đổi tên, nội dung chưa làm".>

## 3. Việc kế tiếp

<Danh sách ngắn, có thứ tự, mỗi việc một dòng, kèm điều kiện bắt đầu.>

## 4. Quyết định đã chốt

<Quyết định + ngày + lý do một dòng. Quyết định kiến trúc phải ghi luôn vào
`docs/DECISIONS.md`.>

## 5. Bẫy đã gặp

<Lỗi tưởng đúng mà sai, thứ suýt làm hỏng dữ liệu, giả định sai về môi trường.>

## 6. Nhật ký

- YYYY-MM-DD: <việc đã làm, file đã đụng, verify kết quả gì, còn mở gì>
