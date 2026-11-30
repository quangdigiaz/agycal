# AGENTS-DEV.md — Bản đồ repo & quy trình kỹ thuật

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


> **Trạng thái: chỉ có khung workspace, chưa có code.** Stack/ngôn ngữ/lưu trữ
> chưa chốt — xem mục "Còn mở" trong [`docs/DECISIONS.md`](docs/DECISIONS.md).

---

## 1. Bản đồ repo

Repo này **là** workspace — một tầng duy nhất, không có thư mục bọc ngoài.

```
agycal/                  # repo (git) = workspace root
├── AGENTS.md            # Luật duy nhất (đọc đầu phiên)
├── AGENTS-DEV.md        # File này — bản đồ + quy trình kỹ thuật
├── ARCHITECTURE.md      # Stub — sẽ viết sau khi chốt stack
├── README.md
├── OWNER-PROFILE.md     # Đọc đầu phiên: anh Quang, xưng hô, văn phong
├── WORKSPACE-STATUS.md
├── MEMORY.md            # Sổ tay bàn giao của task đang mở
├── project-tracker.yaml
├── docs/
│   └── DECISIONS.md     # Quyết định đã chốt / còn mở
├── _tasks/              # Sản phẩm theo ngày — commit cùng repo
│   ├── templates/
│   ├── research/        # YYYY-MM-DD_<topic>.md
│   ├── plans/           # YYYY-MM-DD_<topic>.md | <topic>/plan.md + phase-NN-*.md
│   ├── playbooks/       # plan-<feature>.md
│   ├── memory/          # YYYY-MM-DD.md — nhật ký theo ngày
│   └── archive/         # task đã đóng (DONE-/CLOSED-)
└── tools/
    └── check-layout.mjs # Gate layout + link + tác giả file
```

Quy tắc vị trí: **file luật/trạng thái luôn ở gốc repo** — công cụ agent chỉ tự
nạp file ở gốc, và chỉ file nằm trong repo mới đi theo sang máy/agent khác. Không
có bản sao ngoài repo, không có `AGENTS.local.md`/`MEMORY.<agent>.md`. Nếu thấy
một file như vậy, đó là lỗi — gộp vào file chính và ghi lại trong commit message.

## 2. Quy trình bắt buộc

```
research (vì sao, phương án, bằng chứng)
   → plan (làm gì, thứ tự phase, tiêu chí verify)
      → code + test (theo plan)
         → verify thật (chạy interface, dán số liệu)
            → MEMORY.md + WORKSPACE-STATUS + tracker
```

- Research lưu ở `_tasks/research/YYYY-MM-DD_<topic>.md`, bắt buộc có: câu hỏi,
  bằng chứng (file/dòng/đo đạc), phương án so sánh, khuyến nghị, phần "chưa biết".
- Plan lưu ở `_tasks/plans/`, bắt buộc link về research gốc.
- Plan xong (DONE/CLOSED) thì plan + research + sổ tay cùng chuyển vào
  `_tasks/archive/` với prefix `DONE-`/`CLOSED-`.

## 3. Lệnh chạy

| Mục đích | Lệnh | Ghi chú |
|---|---|---|
| kiểm layout + tác giả | `node tools/check-layout.mjs` | exit 1 = có lỗi; bỏ qua `vendor/`, `.venv/`, `node_modules/` |

Chưa có lệnh cài dependency/test/lint/build — sẽ bổ sung vào bảng này ngay khi
stack được chốt trong `docs/DECISIONS.md`.

Không được bịa lệnh. Lệnh nào chưa chạy được thì ghi rõ "chưa verify" + lý do.

`tools/check-layout.mjs` kiểm 6 nhóm lỗi: thiếu file luật/trạng thái ở gốc; bản sao
luật/trạng thái nằm sai chỗ (`_tasks/`, thư mục con, `AGENTS.local.md`,
`MEMORY.<agent>.md`); file/thư mục lạ trong `_tasks/`; git repo lồng; link markdown
tương đối gãy; file `.md` thiếu dòng `**Tác giả**:` trong 40 dòng đầu. Có
`--root <dir>` để kiểm một bản copy trước khi commit.

## 4. Quy ước kỹ thuật đã chốt

- **Ngôn ngữ tài liệu**: tiếng Việt; định danh code: tiếng Anh.
- **UTC** cho mọi mốc thời gian lưu trữ và so sánh.
- **Một writer cho mỗi bảng/domain**; đọc chéo được, ghi chéo không.
- **Migration idempotent**, có ghi chú đường lùi; không sửa migration đã chạy.
- **Test cách ly**: không test nào được trỏ vào dữ liệu thật của người dùng; thiếu
  hạ tầng test thì test phải fail rõ ràng, không fallback im lặng.
- **Không secret trong repo**; `.env*` bị ignore, mẫu cấu hình dùng `.env.example`
  với giá trị giả.

## 5. Định nghĩa "xong" (dùng chung với AGENTS.md §6)

1. Hành vi đúng được chứng minh qua interface thật.
2. Typecheck/lint/test liên quan xanh, kèm số liệu thật.
3. `MEMORY.md` + `WORKSPACE-STATUS.md` + `project-tracker.yaml` đã cập nhật.
4. File mới/sửa có dòng `**Tác giả**:` đúng người viết (AGENTS.md §9).
5. Không còn TODO ngầm: việc chưa làm được ghi thành mục mở, có chủ sở hữu.
