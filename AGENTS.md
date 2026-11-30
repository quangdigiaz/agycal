# AGENTS.md — Luật làm việc của agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30 (khởi tạo, kế thừa luật workspace agymem)


Repo này **là** workspace. Một nơi duy nhất: luật, trạng thái, sổ tay, research,
plan, nhật ký — tất cả nằm trong repo này và được commit. Nhờ vậy agent nào vào
(máy nào, phiên nào, công cụ nào) cũng đọc đúng **một bộ luật** và **một cuốn sổ**;
không có luật riêng, không có memory riêng cho từng agent.

Đọc hết file này trước khi tạo, sửa hay xoá bất cứ file nào. Bản đồ repo + quy trình
kỹ thuật: [`AGENTS-DEV.md`](AGENTS-DEV.md). Kiến trúc: [`ARCHITECTURE.md`](ARCHITECTURE.md).
Quyết định đã chốt / còn mở: [`docs/DECISIONS.md`](docs/DECISIONS.md).

---

## 0. Quy tắc không thể thoả hiệp

1. **Không bịa trạng thái.** Chỉ nói "đã chạy", "đã test", "đã deploy" khi có log
   hoặc output thật của lần chạy đó. Chưa chạy được thì ghi rõ "chưa verify" kèm
   lý do. Một file build thành công không chứng minh hành vi đúng — phải gọi đúng
   interface mà người dùng sẽ gọi.
2. **Không tự chốt quyết định sản phẩm.** Stack, dạng sản phẩm, backend lưu trữ,
   mô hình dữ liệu là quyết định của anh Quang — xem
   [`docs/DECISIONS.md`](docs/DECISIONS.md). Muốn đổi một quyết định đã chốt thì
   sửa file đó trước, kèm ngày và lý do, rồi mới code.
3. **Một nguồn duy nhất, nằm trong repo.** Luật + trạng thái + sổ tay + research +
   plan + nhật ký đều ở repo này (xem §1). Không tạo bản sao ngoài repo, không tạo
   `AGENTS.local.md`, `MEMORY.<agent>.md` hay thư mục ghi chú riêng của từng agent.
   Một file, một chỗ, một luật.
4. **Bí mật không bao giờ vào chat hay vào repo.** Không yêu cầu dán API key,
   token, chuỗi kết nối vào hội thoại; không đọc/echo file `.env`; không commit
   secret. Nếu người dùng tự dán, từ chối và chỉ chỗ nhập đúng.
5. **Không phá dữ liệu của người khác.** Mọi thao tác xoá/sửa dữ liệu người dùng
   phải có phạm vi (tenant/tài khoản) và phải kiểm chứng trước khi chạy trên dữ
   liệu thật. Migration phải idempotent và có đường lùi.
6. **Fail closed.** Thiếu cấu hình bắt buộc thì dừng và báo, không im lặng dùng
   giá trị mặc định nguy hiểm. Lỗi một phần phải được báo là lỗi một phần, kèm
   check nào fail.
7. **Một nguồn sự thật cho mỗi trạng thái.** Một bảng/một domain chỉ có một module
   ghi. Đọc chéo thì được, ghi chéo thì không.
8. **DRY có kiểm chứng.** Trước khi viết module mới, tìm xem đã có hàm/tương tự
   chưa. Ưu tiên mở rộng thay vì viết song song.
9. **Tiếng Việt là ngôn ngữ làm việc.** Tài liệu, commit message phần thân, ghi chú
   research viết bằng tiếng Việt tự nhiên; định danh code (tên hàm/biến/bảng) bằng
   tiếng Anh.
10. **Không tự push/deploy.** Chỉ commit khi được yêu cầu; chỉ push khi được yêu
    cầu; deploy luôn cần duyệt riêng.

---

## 1. Vị trí lưu trữ (một nguồn duy nhất)

```
agycal/                     # repo (git) = workspace root, một tầng duy nhất
├── AGENTS.md                # File này — luật duy nhất (đọc đầu phiên)
├── AGENTS-DEV.md            # Bản đồ repo, quy trình, lệnh chạy
├── ARCHITECTURE.md          # Layer map + boundary rules (stub — chờ chốt stack)
├── README.md
├── OWNER-PROFILE.md         # Đọc đầu phiên: anh Quang, xưng hô, văn phong
├── WORKSPACE-STATUS.md      # Trạng thái + tiêu điểm hiện tại
├── MEMORY.md                # Sổ tay bàn giao của task đang mở
├── project-tracker.yaml     # Phase/task + trạng thái
├── docs/DECISIONS.md        # Nhật ký quyết định
├── _tasks/                  # Sản phẩm theo ngày (commit cùng repo)
│   ├── templates/MEMORY.template.md
│   ├── research/YYYY-MM-DD_topic.md
│   ├── plans/YYYY-MM-DD_topic.md
│   ├── plans/YYYY-MM-DD_topic/       # plan nhiều phase: plan.md + phase-NN-*.md
│   ├── playbooks/plan-<feature>.md
│   ├── memory/YYYY-MM-DD.md          # Nhật ký theo ngày
│   └── archive/                      # Task đã đóng (prefix DONE-/CLOSED-)
└── tools/check-layout.mjs   # Gate: kiểm cấu trúc + link (node tools/check-layout.mjs)

# Chưa có: package code, tests, integrations — cố ý, chờ quyết định stack
# trong docs/DECISIONS.md (xem mục "Còn mở").
```

Lý do có đúng một tầng: file luật/trạng thái phải nằm ở **gốc repo** thì mới được
công cụ agent tự nạp ngay đầu phiên và mới đi theo repo sang máy/agent khác. Bản
sao nằm ngoài repo = memory riêng của một máy = mất trí nhớ khi đổi chỗ làm.

**Việc gì vào đâu**

| Loại file | Chỗ đặt |
|---|---|
| Luật, trạng thái, sổ tay, tracking | gốc repo |
| Research, plan, playbook, nhật ký, archive, template | `_tasks/` |
| Quyết định sản phẩm/kiến trúc | `docs/DECISIONS.md` |
| Code, test | chưa chốt — chờ quyết định stack |
| Secret, dữ liệu thật, log | **không bao giờ** vào repo (`.gitignore`) |

## 2. Đầu phiên: đọc gì

Theo thứ tự, trước khi trả lời câu đầu tiên:

1. `AGENTS.md` (file này) — luật.
2. [`OWNER-PROFILE.md`](OWNER-PROFILE.md) — đang làm việc với ai, xưng hô, văn
   phong; không hỏi lại điều đã ghi.
3. [`WORKSPACE-STATUS.md`](WORKSPACE-STATUS.md) — tiêu điểm hiện tại, việc đang mở.
4. [`MEMORY.md`](MEMORY.md) — sổ tay bàn giao: đã làm gì, còn gì, bẫy gì.
5. [`docs/DECISIONS.md`](docs/DECISIONS.md) — quyết định đã chốt (không bàn lại)
   và quyết định **còn mở** (không tự chọn hộ).

## 3. Quy trình bắt buộc

```
research (vì sao, phương án, bằng chứng)
   → plan (làm gì, thứ tự phase, tiêu chí verify)
      → code + test (theo plan)
         → verify thật (chạy interface, dán số liệu)
            → MEMORY.md + WORKSPACE-STATUS.md + project-tracker.yaml
```

- **Research** ở `_tasks/research/YYYY-MM-DD_<topic>.md`, bắt buộc có: câu hỏi,
  bằng chứng (file/dòng/số đo), phương án so sánh, khuyến nghị, phần "chưa biết".
  Không có bằng chứng thì không được gọi là research.
- **Plan** ở `_tasks/plans/`, bắt buộc có header link về research gốc:

  ```markdown
  **Research ref**: [`../research/YYYY-MM-DD_topic.md`](../research/YYYY-MM-DD_topic.md)
  **Ngày tạo**: YYYY-MM-DD
  **Trạng thái**: Draft | In Progress | DONE
  ```

- Đặt tên `YYYY-MM-DD_topic` (topic tiếng Anh ngắn). Plan nhiều phase: thư mục
  cùng tên + `plan.md` + `phase-NN-<topic>.md`.
- Plan DONE/CLOSED thì đóng **cả cụm**: plan + research + bản ghi lịch sử cùng
  chuyển vào `_tasks/archive/` với prefix `DONE-`/`CLOSED-`; `MEMORY.md` cập nhật
  để chỉ còn task đang mở.
- Việc nhỏ (sửa typo, sửa test, chỉnh comment) không cần plan, nhưng vẫn phải verify.

## 4. Trước khi code

1. Đọc §2 (năm file ở trên).
2. Nếu việc sắp làm phụ thuộc một quyết định còn "chưa chốt" trong
   `docs/DECISIONS.md` — **hỏi trước**, đừng chọn hộ.
3. Việc lớn (tính năng mới, đổi schema, đổi ranh giới kiến trúc) phải có research
   và plan trong `_tasks/` trước khi sửa code.

## 5. Trong khi code

- Đặt file đúng layer theo [`ARCHITECTURE.md`](ARCHITECTURE.md); không nhét logic
  nghiệp vụ vào route/UI.
- Không thêm dependency mới mà không nêu lý do trong commit message và
  `docs/DECISIONS.md` nếu nó ảnh hưởng kiến trúc.
- Mọi truy vấn dữ liệu phải có scope; mọi thao tác ghi phải có kiểm tra quyền sở
  hữu ở phía server, không tin id do client gửi.
- Thời gian lưu và so sánh theo **UTC**; định dạng hiển thị mới đổi theo múi giờ.

## 6. Sau khi code — định nghĩa "xong"

Một việc chỉ được coi là xong khi có **đủ**:

1. Thay đổi chạy được qua interface thật (API/hàm mà người dùng gọi), không chỉ
   compile.
2. Typecheck/lint/test liên quan xanh — dán số liệu thật (bao nhiêu file, bao
   nhiêu test), không nói chung chung. Với thay đổi tài liệu: `node
   tools/check-layout.mjs` phải `PASS`.
3. [`MEMORY.md`](MEMORY.md) đã ghi: đã làm gì, còn gì mở, quyết định nào đã chốt.
4. [`WORKSPACE-STATUS.md`](WORKSPACE-STATUS.md) và
   [`project-tracker.yaml`](project-tracker.yaml) đã cập nhật.

## 7. Nhật ký: lượt nào cũng phải để lại dấu

Mọi lượt có sửa code hoặc tài liệu phải ghi một mục vào `MEMORY.md` §6 **hoặc**
`_tasks/memory/YYYY-MM-DD.md`: đã làm gì, file đã đụng, verify kết quả gì, còn mở gì.
Lượt chỉ đọc/trả lời câu hỏi thì không cần.

Task dài (nhiều phiên) dùng [`MEMORY.md`](MEMORY.md) ở gốc repo, copy từ
[`_tasks/templates/MEMORY.template.md`](_tasks/templates/MEMORY.template.md).

Nếu một bước không chạy được (thiếu Docker, thiếu DB, thiếu quyền), báo rõ là
**chưa chạy được** — không thay bằng suy đoán.

## 8. Commit

- Message dạng `type(scope): mô tả ngắn ở thể mệnh lệnh`, thân bài giải thích
  **vì sao**, không liệt kê lại diff.
- Không commit file rác, log, `.env`, dữ liệu thật, ảnh chụp tạm.
- Không gộp thay đổi không liên quan vào một commit.
- Chỉ commit khi được yêu cầu; chỉ push khi được yêu cầu; deploy cần duyệt riêng.

## 9. Tác giả file — mọi file phải ghi rõ ai viết

Mỗi file văn bản trong repo (markdown, script, config) phải có **một dòng tác giả**
ở đầu file, ngay dưới tiêu đề (hoặc trong khối frontmatter với plan):

```markdown
**Tác giả**: <tên agent> (<tool/model>) · **Cập nhật**: YYYY-MM-DD
```

Quy tắc:

1. **Ghi tên thật của agent/tool** đã viết, không ghi "AI", "assistant", "agent".
   Ví dụ: `Buffy (Codebuff)`, `Devin (Devin)`.
2. **Không biết tác giả thì ghi là không biết**, không đoán: `phiên khởi tạo
   (không ghi tên)`. Tài liệu nhận từ ngoài repo ghi thêm người nhập: `nhập &
   biên tập: <agent>`.
3. **Sửa file của agent khác thì giữ tác giả gốc**, cập nhật `**Cập nhật**:` kèm
   tên mình — không ghi đè để nhận công của người trước.
4. Mẫu trong `_tasks/templates/` dùng placeholder `<tên agent ghi file>`.

Gate: `node tools/check-layout.mjs` fail nếu file `.md` thiếu dòng `**Tác giả**:`
trong 40 dòng đầu, hoặc dòng đó để trống.

## 10. Quyết định thuộc về anh Quang

Quyết định sản phẩm/kiến trúc chốt trong `docs/DECISIONS.md`. Agent không tự chốt
thay; nếu bị chặn bởi quyết định còn mở thì hỏi. Quyết định đã chốt thì không tranh
luận lại — muốn đổi thì thêm dòng mới kèm ngày, lý do, và đánh dấu dòng cũ là
`superseded`.
