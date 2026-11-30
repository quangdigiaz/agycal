# SETUP-INFO — Thông tin anh Quang điền để setup agycal

**Tác giả**: Devin (Devin) · **Cập nhật**: 2026-11-30


> Anh Quang điền trực tiếp vào file này (thay `<...>`). File nằm trong repo nên
> **tuyệt đối không điền mật khẩu/API key/token** — secret chỉ đi qua `.env`
> (gitignored) hoặc nhập tay trên server, xem mục 5.

## 1. Môi trường test (D9) — ✅ đã chốt: Instabox

Dev box Linux qua SSH:

| Mục | Giá trị |
|---|---|
| Host | `ssh.instabox.sh` |
| Port | `2222` |
| User (SSH token — **điền full vào `.env`, KHÔNG điền ở đây**) | `ibssh_fj3y…` |
| Thư mục làm việc | `/data/home` |

## 2. Tên miền & truy cập

| Mục | Giá trị anh điền |
|---|---|
| Domain cho bản test | `<vd: cal-test.quangdigi.com hoặc http://<ip>:port>` |
| Domain production dự kiến | `<vd: cal.quangdigi.com>` |
| DNS quản ở đâu (Cloudflare?) | `<...>` |

## 3. Tài khoản & email gửi đi (Calnode cần SMTP để gửi xác nhận)

| Mục | Giá trị anh điền |
|---|---|
| SMTP provider dự kiến | `<Resend / SES / Gmail / khác>` |
| Email gửi đi (from) | `<vd: booking@quangdigi.com>` |
| Đã có SMTP credential chưa? | `<có / chưa — chưa thì em hướng dẫn tạo>` |

## 4. Tích hợp cần bật ngay từ đầu (tick chọn)

- [ ] Google Calendar sync
- [ ] Outlook/CalDAV sync
- [ ] Stripe thu cọc
- [ ] Webhook → n8n
- [ ] MCP cho AI agent
- [ ] Embed widget lên website
- [ ] Khác: `<...>`

## 5. Secret — KHÔNG điền vào file này

Các thứ sau **không được viết vào repo/chat**; khi cần, em sẽ hỏi và anh nhập
trực tiếp vào `.env` hoặc trên server:

- SMTP password / API key mail provider
- Stripe secret key & webhook secret
- Google OAuth client secret
- Mật khẩu admin Calnode

## 6. Ghi chú thêm của anh

`<anh ghi gì thêm thì ghi ở đây>`

---

## Cách đưa SSH token cho em (Devin) đăng nhập Instabox

Em cần SSH user đầy đủ (`ibssh_fj3y…`) để `ssh` vào box. Vì repo là public,
anh **không dán** vào file này — thay vào đó anh điền vào file `.env` ở gốc repo
(đã gitignored, chỉ nằm trên máy anh):

```
INSTABOX_SSH_USER=<dán full ibssh_... vào đây>
```

Anh cứ mở `.env` (cạnh file này là `docs/SETUP-INFO.md`, `.env` nằm ở
`C:\Claude\Projects\agycal\.env`), dán token vào, lưu lại rồi bảo em — em sẽ
dùng nó để SSH mà không in ra chat.
Hostname ssh.instabox.sh

Port     2222

URI ssh://ibssh_…@ssh.instabox.sh:2222 (xem .env)