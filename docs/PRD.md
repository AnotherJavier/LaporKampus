# PRD — LaporKampus

| Field | Nilai |
|---|---|
| Versi | 1.0 |
| Tanggal | 2026-12-02 |
| Status | Baseline implementasi |
| Repo | https://github.com/AnotherJavier/LaporKampus |
| Stack | Go 1.26 + Fiber v2, PostgreSQL 16, MongoDB 7, Redis 7 (Asynq) |
| Dokumen terkait | [`README.md`](../README.md), [`ARCHITECTURE.md`](ARCHITECTURE.md), [`adr/0001-layered-architecture.md`](adr/0001-layered-architecture.md), [`LAPORAN_RANCANGAN_SISTEM.md`](LAPORAN_RANCANGAN_SISTEM.md) |

Dokumen ini adalah **sumber kebenaran tunggal** untuk manusia dan AI agent yang
bekerja pada repo ini. Jika kode dan dokumen bertentangan, dokumen ini menang.
Jika dokumen ini perlu berubah, ubah lewat PR tersendiri — bukan diselipkan
diam-diam di dalam PR fitur.

## Daftar isi

1. [Ringkasan](#1-ringkasan)
2. [Tujuan dan non-tujuan](#2-tujuan-dan-non-tujuan)
3. [Aktor dan hak akses](#3-aktor-dan-hak-akses)
4. [Arsitektur yang tidak boleh diubah](#4-arsitektur-yang-tidak-boleh-diubah)
5. [Baseline repo dan gap](#5-baseline-repo-dan-gap)
6. [Kebutuhan fungsional](#6-kebutuhan-fungsional)
7. [Mesin status dan SLA](#7-mesin-status-dan-sla)
8. [Kontrak API](#8-kontrak-api)
9. [Model data](#9-model-data)
10. [Aturan kerja untuk AI agent](#10-aturan-kerja-untuk-ai-agent)
11. [Rencana implementasi](#11-rencana-implementasi)
12. [Kriteria penerimaan](#12-kriteria-penerimaan)
13. [Risiko dan asumsi](#13-risiko-dan-asumsi)

---

## 1. Ringkasan

LaporKampus adalah helpdesk tiket layanan akademik kampus. Mahasiswa membuka
tiket, agen menangani sesuai SLA, supervisor memantau beban kerja dan eskalasi,
administrator mengelola pengguna dan kategori layanan.

Satu biner menjalankan tiga peran (`APP_ROLE`): `api`, `worker`, atau `all`
(khusus pengembangan).

## 2. Tujuan dan non-tujuan

**Tujuan**

1. CRUD tiket dengan mesin status yang tervalidasi.
2. SLA per kategori dan eskalasi otomatis.
3. Penugasan agen dengan batas beban kerja yang aman terhadap konkurensi.
4. Utas pesan dan CSAT pada MongoDB.
5. Notifikasi asinkron lewat transactional outbox.

**Non-tujuan (di luar cakupan)**

- Aplikasi frontend.
- Integrasi SSO kampus / LDAP.
- Pengiriman surel nyata (cukup disimulasikan lewat logger).
- Multi-tenant.

## 3. Aktor dan hak akses

Peran: `mahasiswa`, `agen`, `supervisor`, `admin`.

| Aksi | mahasiswa | agen | supervisor | admin |
|---|:--:|:--:|:--:|:--:|
| Buat tiket | ✓ | ✓ | ✓ | ✓ |
| Lihat tiket sendiri | ✓ | – | – | – |
| Lihat semua tiket | – | ✓ | ✓ | ✓ |
| Ambil / tugaskan tiket | – | ✓ | ✓ | ✓ |
| Ubah status | terbatas | ✓ | ✓ | ✓ |
| Tulis utas | ✓ | ✓ | ✓ | ✓ |
| Isi CSAT | ✓ | – | – | – |
| Dasbor & laporan | – | – | ✓ | ✓ |
| Kelola kategori & SLA | – | – | – | ✓ |
| Kelola pengguna & peran | – | – | – | ✓ |

Permission key yang dipakai `middleware.RequirePermission`:

```
ticket:create   ticket:read:own  ticket:read:all  ticket:assign
ticket:update   ticket:close     ticket:manage    category:manage
ticket:escalate user:manage      dashboard:read
```

## 4. Arsitektur yang tidak boleh diubah

```
main → config → route → middleware → helper
                  │
                  └→ app/service → app/repository → app/model
```

Aturan keras:

- **Tidak ada** paket `controller`, `handler`, atau `dto`.
- Service adalah use case **sekaligus** handler Fiber (`*fiber.Ctx`).
- `app/model` tidak mengimpor paket internal lain.
- `app/repository` hanya mengimpor `model` + driver database.
- `route` mengimpor `service`, `middleware`, `helper`.
- `main.go` adalah satu-satunya composition root.
- Module path `github.com/vyerru/lapor-kampus` **tidak boleh** diubah.

Detail tambahan ada di [`ARCHITECTURE.md`](ARCHITECTURE.md).

## 5. Baseline repo dan gap

Yang sudah tersedia di `main`:

- `app/model` — entitas user, auth, ticket, category, notification, common.
- `migrations/000001_init` — `users`, `refresh_tokens`, `categories`,
  `tickets`, `ticket_outbox`.
- `config` — env, logger, perakitan Fiber, queue.
- `database` — pool pgx dan client Mongo.
- `helper` — response, error, context, JWT, security, validasi, cursor,
  permission set.
- `middleware` — request ID, recover, helmet, CORS, logger, bearer auth,
  authorization.
- `route` — health dan readiness.
- `worker.go` — kerangka server Asynq.
- Docker, Compose, Makefile, CI, docs.

**Gap yang harus ditutup sebelum fitur baru** (semua sudah terverifikasi
terhadap `main` pada commit `6012ff0`):

| ID | Gap | Dampak | Prioritas |
|---|---|---|---|
| G1 | `main.go` tidak memanggil `route.Register`; `config.NewApp` hanya memasang penangkap 404 | `/api/v1/health` tidak tersedia saat aplikasi dijalankan | P0 |
| G2 | Error handler `config` belum memetakan `helper.AppError`; masih `fiber.Map`, kode `INTERNAL`, tanpa `fields` | Kontrak error tidak konsisten dengan helper | P0 |
| G3 | Middleware global (request ID, recover, helmet, CORS, logger) belum dipasang | Tidak ada `request_id`, tidak ada header keamanan | P0 |
| G4 | `pool.Close()` dan disconnect Mongo memakai `defer` di `startAPI` yang langsung `return` | Koneksi ditutup saat server masih berjalan | P0 |
| G5 | `tests/integration` memakai signature `config.NewApp(logger, deps)` yang tidak ada, dan tidak dijalankan CI | Uji integrasi tidak pernah terbukti | P0 |
| G6 | `app/repository` dan `app/service` masih kosong | Belum ada domain logic | P1 |
| G7 | Worker belum punya handler task; relay outbox belum ada | Notifikasi belum berfungsi | P2 |

Perbaikan G1–G5 adalah **milestone M0**. Jangan mengerjakan fitur baru sebelum
M0 selesai, karena semua endpoint akan tampak "hijau di CI" tetapi tidak
berjalan saat `make run`.

## 6. Kebutuhan fungsional

| Kode | Kebutuhan | Prioritas | Kriteria penerimaan |
|---|---|---|---|
| FR-01 | Registrasi dengan validasi email dan kekuatan password | P0 | Password lemah atau email tidak valid → `422 VALIDATION_ERROR` |
| FR-02 | Login, refresh, logout, `GET /auth/me` | P0 | Access 15 menit, refresh 7 hari, refresh disimpan sebagai hash |
| FR-03 | Admin mengelola pengguna dan menetapkan peran | P1 | Role di luar 4 peran → `422` |
| FR-04 | Admin mengelola kategori dan kebijakan SLA | P1 | `sla_hours` 1..720 |
| FR-05 | Buat tiket | P0 | `code` unik, `due_at` dihitung dari SLA kategori, outbox ditulis dalam transaksi yang sama |
| FR-06 | Daftar dan detail tiket | P0 | Paginasi kursor, filter status/kategori/assignee |
| FR-07 | Penugasan tiket dengan kuota agen | P1 | Uji konkurensi tidak pernah melewati kuota |
| FR-08 | Transisi status tervalidasi | P0 | Transisi ilegal → `422 INVALID_TRANSITION`, tercatat di audit |
| FR-09 | Utas pesan dan metadata lampiran | P1 | Hanya pemilik tiket dan agen terkait |
| FR-10 | Notifikasi perubahan status secara asinkron | P2 | API tetap `201` saat Redis mati |
| FR-11 | Pemantauan SLA dan eskalasi | P2 | Tiket lewat `due_at` dan belum selesai dieskalasi ke supervisor |
| FR-12 | CSAT setelah tiket selesai | P2 | Satu review per tiket (unique index) |
| FR-13 | Dasbor dan laporan kepatuhan SLA | P2 | Ringkasan status dan kepatuhan |
| FR-14 | Audit perubahan tiket | P1 | Pelaku, waktu, dan perubahan dari→ke |
| FR-15 | Health dan readiness | P0 | `/health` tanpa dependency; `/readyz` cek Postgres + Mongo |

## 7. Mesin status dan SLA

Status: `OPEN`, `ASSIGNED`, `IN_PROGRESS`, `WAITING_USER`, `RESOLVED`, `CLOSED`.

| Dari | Ke | Pemicu | Pelaku |
|---|---|---|---|
| `OPEN` | `ASSIGNED` | penugasan | agen, supervisor |
| `ASSIGNED` | `IN_PROGRESS` | mulai menangani | agen |
| `IN_PROGRESS` | `WAITING_USER` | menunggu tanggapan | agen |
| `WAITING_USER` | `IN_PROGRESS` | balasan pengguna | mahasiswa |
| `IN_PROGRESS` | `RESOLVED` | menyatakan selesai | agen |
| `RESOLVED` | `CLOSED` | konfirmasi penutupan | mahasiswa, supervisor |
| `RESOLVED` | `OPEN` | buka kembali | mahasiswa |
| `OPEN` / `ASSIGNED` | `CLOSED` | pembatalan | supervisor |

Transisi harus berupa **fungsi murni** yang dapat diuji tanpa database, dan
menolak sisanya dengan `INVALID_TRANSITION`.

SLA:

```
due_at      = created_at + category.sla_hours
terlampaui  = now > due_at AND status NOT IN (RESOLVED, CLOSED)
```

Semua waktu disimpan sebagai `TIMESTAMPTZ` dan dihitung dalam UTC.

## 8. Kontrak API

Base path: `/api/v1`.

Respons sukses:

```json
{ "success": true, "message": "...", "data": {}, "meta": {} }
```

Respons gagal:

```json
{
  "success": false,
  "code": "NOT_FOUND",
  "message": "...",
  "fields": {},
  "request_id": "..."
}
```

Kode error yang diizinkan:

```
VALIDATION_ERROR     BAD_REQUEST          UNAUTHORIZED        FORBIDDEN
NOT_FOUND            CONFLICT             INVALID_TRANSITION  AGENT_CAPACITY_EXCEEDED
UNSUPPORTED_MEDIA_TYPE  NOT_ACCEPTABLE    TOO_MANY_REQUESTS
RATE_LIMITED         INTERNAL_ERROR       SERVICE_UNAVAILABLE
```

Endpoint yang direncanakan:

| Method | Path | Hak akses |
|---|---|---|
| GET | `/health` | publik |
| GET | `/readyz` | publik |
| POST | `/auth/register` | publik |
| POST | `/auth/login` | publik |
| POST | `/auth/refresh` | publik |
| POST | `/auth/logout` | terautentikasi |
| GET | `/auth/me` | terautentikasi |
| GET | `/users` | `user:manage` |
| GET | `/users/:id` | `user:manage` |
| POST | `/users` | `user:manage` |
| PUT | `/users/:id` | `user:manage` |
| PATCH | `/users/:id` | `user:manage` |
| PATCH | `/users/:id/role` | `user:manage` |
| PATCH | `/users/:id/active` | `user:manage` |
| GET | `/categories` | terautentikasi |
| POST | `/categories` | `category:manage` |
| PUT | `/categories/:id` | `category:manage` |
| PATCH | `/categories/:id` | `category:manage` |
| DELETE | `/categories/:id` | `category:manage` |
| GET | `/tickets` | `ticket:read:own` / `ticket:read:all` |
| POST | `/tickets` | `ticket:create` |
| GET | `/tickets/:id` | pemilik atau `ticket:read:all` |
| POST | `/tickets/:id/assign` | `ticket:assign` |
| PATCH | `/tickets/:id/status` | `ticket:update` |
| GET | `/tickets/:id/messages` | pemilik atau agen yang saat ini ditugaskan |
| POST | `/tickets/:id/messages` | pemilik atau agen yang saat ini ditugaskan |
| POST | `/tickets/:id/csat` | pemilik tiket |
| POST | `/tickets/:id/escalate` | `ticket:escalate` |
| GET | `/notifications` | terautentikasi; hanya milik sendiri |
| GET | `/notifications/unread-count` | terautentikasi |
| POST | `/notifications/:id/read` | pemilik notifikasi |
| POST | `/notifications/read-all` | terautentikasi |
| GET | `/dashboard/summary` | `dashboard:read` |
| GET | `/dashboard/agents` | `dashboard:read` |

Aturan paginasi: daftar memakai **cursor** (`limit`, `cursor`), maksimum 100.
Jangan menambah endpoint di luar tabel ini tanpa memperbarui PRD.

### Kontrak FR-03 — admin user + peran + status aktif

- Hanya peran `admin`; permission `user:manage`.
- `POST /users`: `model.CreateUserRequest`
  (`username`, `email`, `password`, `role`, `is_active` opsional);
  `role` salah satu `mahasiswa`, `agen`, `supervisor`, `admin`.
- `PUT /users/:id`: `model.ReplaceUserRequest`
  (`username`, `email`, `role`, `is_active`).
- `PATCH /users/:id`: `model.PatchUserRequest`
  (`username`, `email`, `role`, `is_active`, semua opsional; patch kosong `400`).
- `PATCH /users/:id/role`: `model.AssignRoleRequest`; `role` wajib salah
  satu empat peran; role di luar itu `422`.
- `PATCH /users/:id/active`: `model.SetActiveRequest`; `is_active` wajib
  `true` atau `false`.
- `GET /users`: `limit`, `cursor`, `search`, `is_active`, `role`;
  output `data`, `meta`, `next_cursor`, `has_more`.
- `GET /users`, `GET /users/:id`, `POST`, `PUT`, `PATCH`, dan patch role +
  active mengembalikan `model.User`, tidak pernah password/hash.
- `ErrNotFound` `404`, `ErrDuplicate` `CONFLICT`, validation `422`,
  unauthorized `401`, forbidden `403`.
- Tidak ada hard-delete; `is_active=false` untuk menonaktifkan user.
- Username + email `trim`; password `helper.HashPassword`; public register
  tetap `mahasiswa` + mass-assignment peran ditolak.
- Revocation access/refresh, safeguard self-role/self-deactivate, dan last
  admin mengikuti kontrak safeguards FR-03 di bawah (token_version + `403`/`409`).

### Kontrak FR-09 — pesan + metadata attachment

- `POST /tickets/:id/messages`: `model.CreateTicketMessageRequest`
  (`body`, `attachments`, `attachments` max 10).
- `body` required `1..5000`; trim + whitespace-only ditolak.
- `model.Attachment`: `filename` required `1..255`, `url` required `url`
  max 2048, `mime_type` optional max 120, `size` optional integer min 0
  (byte); **metadata saja, binary upload tidak termasuk**.
- `id`, `ticket_id`, `author_id`, `created_at` server-side UTC;
  Mongo `_id` + API `id`; no client injection.
- `model.TicketMessage`: `id`, `ticket_id`, `author_id`, `body`,
  `attachments`, `created_at`.
- `GET /tickets/:id/messages`: `limit`, `cursor`, `has_more`, `next_cursor`;
  `limit=1..100`; keyset `(created_at,id)`; kronologis `created_at ASC`;
  invalid `id`, `cursor`, `limit`, body, attachment `422/400` sesuai helper.
- POST `201`; no edit/delete; response memakai `helper.Created` /
  `helper.SuccessCursor`.
- Pemilik tiket + agen yang saat ini `assignee_id`; `mahasiswa` lain +
  `agen` lain + `supervisor` + `admin` tidak otomatis; `404` vs `403`
  sesuai anti-leak; no status restriction.
- Ticket PostgreSQL diverifikasi sebelum tulis Mongo; no transaksi
  lintas database; no driver type di `app/model`.
- Mongo `ticket_messages`; index `(ticket_id, created_at)`; `EnsureIndexes`.
- `repository.MessageRepository`, `route.MessageHandler`, inert
  `registerMessages`; service implementation menyusul.

### Kontrak FR-12 — CSAT

- `POST /tickets/:id/csat`: `model.CreateCSATRequest`.
- `score` required integer `1..5`; `comment` optional trim max 1000.
- `model.CSATReview`: `id`, `ticket_id`, `score`, `comment`, `created_at`.
- **Pemilik**; status `RESOLVED` atau `CLOSED`; **satu review per ticket**.
- `created_at` server UTC; no author field; no `GET`, `PUT`, `PATCH`,
  `DELETE`; review immutable.
- Concurrent insertion exactly one wins; unique violation `ErrDuplicate`
  → `CONFLICT`, optional `CSAT_ALREADY_SUBMITTED`; `ErrNotFound` `404`.
- Mongo `csat_reviews`; unique index `ticket_id`; `EnsureIndexes`.
- `repository.CSATRepository`, `route.CSATHandler`, inert `registerCSAT`.
- Invalid status + invalid + forbidden + duplicate + concurrent test.

### Kontrak FR-10 — notifikasi in-app

Detail lengkap: [`CONTRACTS_N1_EXTENDED.md`](CONTRACTS_N1_EXTENDED.md) §1.

- Outbox `ticket_outbox` ditulis di transaksi tiket; relay 5 detik memakai
  `FOR UPDATE SKIP LOCKED`, lalu task Asynq `notification:send`.
- Worker `INSERT notifications ON CONFLICT (outbox_id,user_id) DO NOTHING`;
  retry tidak menggandakan notifikasi.
- Event: `ticket.created`, `ticket.assigned`, `ticket.status_changed`,
  `ticket.message_created`, `ticket.escalated`.
- Tabel `notifications` (migration `000003`): `outbox_id`, `user_id`,
  `ticket_id` nullable, `type`, `title`, `body`, `read_at`, `created_at`;
  unique `(outbox_id,user_id)`; index user + partial unread.
- `GET /notifications` keyset `(created_at,id)` DESC, `limit=1..100`,
  `unread=true`; `GET /notifications/unread-count`;
  `POST /notifications/:id/read` idempoten; `POST /notifications/read-all`.
- Penerima: lihat tabel di dokumen kontrak; nonaktif dilewati; maksimum 50.
- API tetap `201` saat Redis mati; kegagalan enqueue di-retry dengan backoff
  `30s, 2m, 10m, 1h, 6h`, lalu dead-letter setelah 6 percobaan
  (5 retry penuh memakai seluruh selang backoff).
- Retensi 90 hari; belum ada purge otomatis.

### Kontrak FR-11 — eskalasi SLA

Detail lengkap: [`CONTRACTS_N1_EXTENDED.md`](CONTRACTS_N1_EXTENDED.md) §2.

- Tiket aktif dengan `due_at < NOW()` dipindai task `sla:scan` tiap 60 detik.
- `POST /tickets/:id/escalate` permission `ticket:escalate`
  (supervisor + admin); body `model.EscalateTicketRequest`
  (`reason` wajib `10..1000`, `priority` opsional).
- Efek atomik: prioritas naik satu tingkat maksimum `URGENT` (tidak pernah
  turun), supervisor tujuan = supervisor aktif dengan tiket aktif paling
  sedikit, catat `ticket_escalations`, tulis outbox `ticket.escalated`.
- `due_at` **tidak** diubah; eskalasi tidak mereset SLA.
- Cooldown otomatis 24 jam, manual 1 jam → `409 ESCALATION_COOLDOWN`.
- `RESOLVED`/`CLOSED` → `422 INVALID_TRANSITION`.
- Tabel `ticket_escalations` (migration `000004`): `ticket_id`,
  `escalated_by` nullable (NULL = sistem), `reason`, `from_priority`,
  `to_priority`, `assignee_id` nullable, `created_at`.
- Tanpa supervisor aktif: eskalasi tetap dicatat, assignee tidak diubah,
  admin dinotifikasi.

### Kontrak FR-13 — dasbor dan kepatuhan SLA

Detail lengkap: [`CONTRACTS_N1_EXTENDED.md`](CONTRACTS_N1_EXTENDED.md) §3.

- Rentang `from`/`to` (`YYYY-MM-DD` atau RFC3339), default 30 hari,
  timezone `APP_TIMEZONE` (default `Asia/Jakarta`), maksimum 366 hari.
- Filter `priority`, `category_id`; permission `dashboard:read`.
- Denominator = tiket dengan `resolved_at` pada rentang; numerator =
  `resolved_at <= due_at`; `compliance_pct` 2 desimal, `0` bila denominator 0.
- `overdue` = tiket aktif dengan `due_at < now`, di luar denominator.
- `GET /dashboard/summary` → `range`, `tickets` (total/open/assigned/
  in_progress/waiting_user/resolved/closed/overdue), `sla`
  (resolved/on_time/breached/compliance_pct), `csat` (reviews/average).
- `GET /dashboard/agents` → array `agent_id`, `username`, `assigned`,
  `resolved`, `on_time`, `breached`, `compliance_pct`,
  `avg_resolution_hours`; urut compliance DESC, resolved DESC, username ASC.
- Index laporan di migration `000005`; tanpa cache di v1.

### Kontrak FR-03 safeguards — token dan admin terakhir

Detail lengkap: [`CONTRACTS_N1_EXTENDED.md`](CONTRACTS_N1_EXTENDED.md) §4.

- Migration `000006` menambah `users.token_version` (default 0).
- Access token membawa klaim `ver`; beda dengan DB → `401 TOKEN_REVOKED`.
- Role berubah / user dinonaktifkan / password direset → naikkan
  `token_version` + cabut seluruh refresh token.
- Admin tidak boleh mengubah role atau menonaktifkan dirinya sendiri →
  `403 CANNOT_MODIFY_SELF`.
- Perubahan yang menyisakan nol admin aktif → `409 LAST_ADMIN_PROTECTED`,
  dicek dengan `FOR UPDATE` agar dua request paralel tidak lolos.
- Tidak ada hard-delete; hanya `is_active=false`.

### Kontrak F13 — rate limiting

Detail lengkap: [`CONTRACTS_N1_EXTENDED.md`](CONTRACTS_N1_EXTENDED.md) §5.

- Redis fixed-window atomik; reset di batas window; fail-open bila Redis error.
- Limit awal: global user 300/menit, global IP 60/menit, login 5/menit,
  register 3/jam, refresh 30/menit, write 60/menit, pesan 30/menit,
  CSAT 5/menit, baca notifikasi 120/menit.
- `429 RATE_LIMITED` + `Retry-After` + `X-RateLimit-*`.
- `/health` dan `/readyz` dikecualikan; IP `X-Forwarded-For` hanya dipercaya
  bila `TRUSTED_PROXIES` diisi.
- Unit test `miniredis`; integration test Redis di CI; demo lewat
  `tools/loadtest`.

## 9. Model data

**PostgreSQL** (sudah ada di `migrations/000001_init.up.sql`):

`users`, `refresh_tokens`, `categories`, `tickets`, `ticket_outbox`.

Sudah ditambahkan: `ticket_events` (`000002`), `notifications` (`000003`),
`ticket_escalations` (`000004`), index dasbor (`000005`), dan
`users.token_version` (`000006`). Tidak ada `sla_policies` di v1: SLA tetap
per kategori (`sla_hours`), `due_at` tidak diubah saat eskalasi.

**MongoDB:**

| Koleksi | Field | Catatan |
|---|---|---|
| `ticket_messages` | `ticket_id`, `author_id`, `body`, `attachments[]`, `created_at` | indeks `(ticket_id, created_at)` |
| `csat_reviews` | `ticket_id`, `score`, `comment`, `created_at` | unique index `ticket_id` |

Aturan: ID numerik untuk PostgreSQL, `ObjectID` untuk MongoDB. Tidak ada
transaksi lintas database; konsistensi antar-database diselesaikan lewat outbox
dan idempotensi.

## 10. Aturan kerja untuk AI agent

**Wajib dibaca sebelum menulis kode:** `README.md`, `docs/ARCHITECTURE.md`,
`docs/PRD.md`, dan file di direktori yang akan diubah.

### Dilarang

1. Membuat `controller`, `handler`, `dto`, atau layer baru.
2. Mengubah module path, `go.mod`, `go.sum`, atau `.github/workflows` kecuali
   tugasnya memang itu dan disetujui reviewer.
3. Mengubah file di luar kepemilikan branch (lihat tabel kepemilikan).
4. Memakai `fmt.Print` untuk logging; gunakan `slog` yang sudah dirakit.
5. Mengembalikan `error` mentah ke HTTP; selalu lewat `helper.AppError`.
6. Membuat endpoint, field, atau tabel yang tidak ada di PRD tanpa PR dokumen.
7. Menambah dependensi baru tanpa persetujuan pemilik `go.mod`.
8. Melakukan `force-push` atau squash terhadap branch bersama.

### Wajib

1. Semua respons lewat `helper.Success`, `SuccessList`, `Created`,
   `NoContent`, atau `SuccessCursor`.
2. Semua kegagalan bisnis lewat helper (`NotFound`, `Conflict`, `Validation`,
   `NewError`, dst).
3. Validasi input sebelum menyentuh database (`helper.Validate`).
4. Query database memakai `helper.RequestContext(c)` (timeout 5 detik).
5. Operasi multi-tabel memakai `repository.TxManager`.
6. Setiap aturan bisnis punya unit test berbasis tabel kasus.
7. `make fmt`, `make lint`, dan `make test` lulus sebelum push.
8. Commit kecil dengan Conventional Commits; satu commit = satu maksud.

### Kepemilikan file

| Pemilik | Direktori |
|---|---|
| Irshad | `app/model/`, `config/`, `database/`, `migrations/`, `docs/`, `.github/`, file root |
| Javier | `app/service/`, `helper/`, `middleware/`, `route/` |
| Pablo | `app/repository/`, `tests/integration/`, `tools/` |

Perubahan lintas pemilik: buka PR ke pemilik file, atau minta pemiliknya
menambahkan kontrak lebih dulu (interface/tipe), baru implementasi menyusul.

### Definition of Done

- [ ] Perilaku sesuai FR yang dituju, tanpa endpoint di luar PRD.
- [ ] Unit test untuk aturan baru; integration test bila menyentuh database.
- [ ] `make fmt`, `make lint`, `make test` hijau.
- [ ] CI hijau (3 job: quality, lint, vuln).
- [ ] Tidak ada `TODO` menggantung tanpa issue.
- [ ] Deskripsi PR menjelaskan apa, mengapa, dan cara menguji.

## 11. Rencana implementasi

| Milestone | Fokus | Branch contoh | Selesai bila |
|---|---|---|---|
| M0 | Wiring dan kontrak | `feat/irsad/wire-app`, `test/pablo/integration-harness` | `main` menyajikan `/api/v1/health`, error envelope konsisten, integration test jalan di CI |
| M1 | Auth + RBAC | `feat/javier/auth-service`, `feat/pablo/user-repo` | 4 peran bisa login; 401/403 teruji |
| M2 | Domain tiket | `feat/irsad/ticket-model`, `feat/javier/ticket-service`, `feat/pablo/ticket-repo` | buat/lihat/ubah status + SLA + kuota |
| M3 | MongoDB + async | `feat/pablo/message-repo`, `feat/irsad/outbox-relay` | utas, CSAT, notifikasi, tahan Redis mati |
| M4 | SLA + laporan | `feat/javier/escalation`, `feat/pablo/dashboard-repo` | eskalasi otomatis, dasbor, pengerasan |

Urutan merge dalam satu milestone mengikuti dependensi:

```
model → repository → service → route
```

## 12. Kriteria penerimaan

1. Semua FR prioritas P0 dan P1 terimplementasi dan dapat didemokan.
2. Unit test aturan bisnis mencapai cakupan ≥ 90%.
3. Uji konkurensi membuktikan kuota agen tidak terlampaui.
4. Tiket tetap dapat dibuat saat Redis/worker mati; outbox terkirim setelah pulih.
5. `docker compose --profile app up` menjalankan seluruh sistem; `/readyz` OK.
6. CI hijau di `main`.

## 13. Risiko dan asumsi

| Risiko | Mitigasi |
|---|---|
| Scope creep | endpoint/field baru wajib lewat PR dokumen |
| Dua orang mengedit file yang sama | kepemilikan direktori + kontrak interface lebih dulu |
| `main` merah | branch protection: wajib PR + CI hijau; review/approval tidak wajib |
| Dependabot noise | rebase lalu merge atau tutup setiap bulan |
| Integration test tidak jalan | M0 menambahkan job CI dengan service container |

Asumsi lingkungan:

- PostgreSQL 16, MongoDB 7, Redis 7 melalui Docker Compose.
- Port host: Postgres `5433`, MongoDB `27018`, Redis `6380`.
- Port internal container: `5432`, `27017`, `6379`.
- Jam sistem sinkron dan seluruh perhitungan memakai UTC.
- `go.mod` memakai `go 1.26.0`; image builder Docker memakai `golang:1.27-alpine`.
