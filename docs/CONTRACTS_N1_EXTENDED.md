# Kontrak N1-EXTENDED — FR-10, FR-11, FR-13, FR-03 safeguards, F13

Status: **FROZEN** · Basis: `main` setelah PR #36 · Diperbarui: 2026-12-08

Dokumen ini melengkapi [`PRD.md`](PRD.md). Bila ada pertentangan, PRD menang
untuk API/FR; dokumen ini menang untuk detail operasional yang belum ada di PRD.
Kontrak yang sudah merged tidak diubah di tengah fitur — buka PR kontrak baru.

Keputusan di bawah memakai praktik standar service desk dan pola yang **sudah
ada di repo**: `ticket_outbox`, `due_at`, `ticket_events`, Asynq, Redis, serta
referensi `MODUL_12` (outbox → queue → worker idempoten).

---

## 1. FR-10 — Notifikasi in-app asinkron

### Alur

```
transaksi tiket → ticket_outbox (satu baris per event)
relay (5 dtk) → SELECT ... FOR UPDATE SKIP LOCKED → task Asynq notification:send
worker → INSERT notifications ON CONFLICT (outbox_id,user_id) DO NOTHING
```

- Outbox ditulis **di transaksi yang sama** dengan perubahan tiket/eskalasi.
- API tidak menunggu Redis. Redis mati → baris outbox tetap `pending`,
  `POST` tiket tetap `201`.
- Relay menandai `processed_at` hanya setelah task berhasil di-enqueue.
- Enqueue gagal → `attempts++`, `available_at = NOW() + backoff`:
  `30s, 2m, 10m, 1h, 6h`; setelah 6 percobaan `processed_at` diisi dan error
  dicatat (dead-letter). Task Asynq tetap punya retry sendiri (maks 5).

### Event dan penerima

| Event | Penerima (dedupe, kecuali aktor) |
|---|---|
| `ticket.created` | supervisor + admin |
| `ticket.assigned` | assignee |
| `ticket.status_changed` | requester + assignee |
| `ticket.message_created` | lawan bicara (requester ↔ assignee); tanpa assignee → supervisor |
| `ticket.escalated` | assignee sebelum eskalasi + supervisor + admin |

> Pada eskalasi, `assignee` yang dimaksud adalah pemegang tiket **sebelum**
> reassignment, yaitu agen yang pekerjaannya diambil alih. Supervisor tujuan
> sudah tercakup dalam kelompok `supervisor`, sehingga agen lama tetap
> menerima notifikasi meskipun `assignee_id` tiket sudah pindah.

Maksimum 50 penerima per event. Penerima nonaktif (`is_active=false`) dilewati.
Judul/body disusun worker dari `event_type` + payload; payload memuat
`ticket_id`, `ticket_code`, `actor_id`, `recipient_ids`, `occurred_at`.

### Tabel `notifications` (migration `000003`)

`id`, `outbox_id`, `user_id`, `ticket_id` (nullable), `type`, `title`, `body`,
`read_at` (nullable), `created_at`. Unique `(outbox_id, user_id)`.
Index: `(user_id, created_at DESC, id DESC)` dan partial `(user_id) WHERE read_at IS NULL`.

`outbox_id` **tidak** memakai FK: riwayat notifikasi user harus tetap ada bila
baris outbox lama dibersihkan.

### API

| Method | Path | Akses |
|---|---|---|
| GET | `/notifications` | user login; hanya miliknya |
| GET | `/notifications/unread-count` | user login |
| POST | `/notifications/:id/read` | pemilik baris |
| POST | `/notifications/read-all` | user login |

- `GET /notifications`: `limit=1..100` (default 20), `cursor` keyset
  `(created_at,id)` DESC, `unread=true` opsional; respons
  `helper.SuccessCursor` (`data`, `next_cursor`, `has_more`).
- `GET /notifications/unread-count` → `data: {"count": n}`.
- `POST /notifications/:id/read` idempoten; `read_at` diisi hanya bila masih
  null; baris user lain `404` (anti-leak), bukan `403`.
- `POST /notifications/read-all` → `data: {"updated": n}`.
- Tidak ada endpoint create/delete notifikasi dan tidak ada permission
  `notification:send` lewat HTTP.

### Retensi

Notifikasi disimpan 90 hari. Pembersihan tidak otomatis di v1; operasi manual
`DELETE FROM notifications WHERE created_at < NOW() - INTERVAL '90 days'`
didokumentasikan di runbook. Outbox terproses boleh dibersihkan setelah 30 hari.

---

## 2. FR-11 — Pemantauan SLA dan eskalasi

### Definisi

- SLA tiket = `due_at` yang sudah dihitung saat pembuatan
  (`created_at + categories.sla_hours`). Eskalasi **tidak** mengubah `due_at`.
- Tiket terlambat = status aktif (`OPEN`, `ASSIGNED`, `IN_PROGRESS`,
  `WAITING_USER`) dan `due_at < NOW()`.

### Trigger

- **Otomatis:** task Asynq `sla:scan` setiap 60 detik (scheduler Redis,
  aman multi-instance). Batch maksimum 100 tiket per scan.
- **Manual:** `POST /tickets/:id/escalate`, permission `ticket:escalate`
  (supervisor + admin).
- Cooldown otomatis **24 jam** per tiket; manual **1 jam** per tiket.
  Pelanggaran cooldown → `409 ESCALATION_COOLDOWN`.
- Tiket `RESOLVED`/`CLOSED` tidak boleh dieskalasi → `422 INVALID_TRANSITION`.

### Efek satu eskalasi (atomik)

1. Naikkan prioritas satu tingkat, maksimum `URGENT`
   (`LOW→NORMAL→HIGH→URGENT`); bila request menyebut prioritas, pakai itu
   tetapi tidak boleh menurunkan prioritas saat ini.
2. Tentukan supervisor tujuan: supervisor aktif dengan tiket aktif paling
   sedikit (tie-break `id` terkecil). Bila tidak ada supervisor, biarkan
   assignee dan eskalasi tetap dicatat + notifikasi admin.
3. `assignee_id` tiket diisi supervisor tujuan **hanya bila** assignee saat ini
   bukan supervisor; agen tetap pemilik pekerjaan sampai supervisor mengambil
   alih.
4. Tulis `ticket_escalations`, event outbox `ticket.escalated`, dan update
   tiket dalam **satu transaksi PostgreSQL**.

### Tabel `ticket_escalations` (migration `000004`)

`id`, `ticket_id`, `escalated_by` (NULL = sistem), `reason`, `from_priority`,
`to_priority`, `assignee_id` (supervisor tujuan, nullable), `created_at`.
Index `(ticket_id, created_at DESC)`. `ON DELETE SET NULL` untuk user.

### Request/response

```json
POST /api/v1/tickets/42/escalate
{"reason": "Tidak ada respons lebih dari 24 jam", "priority": "URGENT"}
```

- `reason` wajib `10..1000` karakter (trim).
- `priority` opsional, salah satu empat nilai.
- Respons `200`:

```json
{"ticket": {...}, "escalation": {"id": 1, "ticket_id": 42, "escalated_by": 7,
 "reason": "...", "from_priority": "HIGH", "to_priority": "URGENT",
 "assignee_id": 3, "created_at": "..."}}
```

- Alasan otomatis: `"SLA terlampaui: due_at <timestamp>"`.
- `ErrNotFound` `404`, `ErrStateConflict` `422`, cooldown `409`.

### Worker

`worker.go`: `mux.HandleFunc(model.TaskSendNotification, ...)` dan
`mux.HandleFunc(model.TaskScanSLA, ...)`; scheduler mendaftarkan `sla:scan`
setiap menit dengan `asynq.Unique(55*time.Second)`. Handler scan tidak
mengirim HTTP dan tidak butuh user login.

---

## 3. FR-13 — Dasbor dan laporan kepatuhan SLA

### Formula (dibekukan)

- `resolved_at` diisi saat tiket **pertama kali** masuk `RESOLVED` atau
  `CLOSED`. Reopen tidak menghapus `resolved_at` lama; penyelesaian berikutnya
  memakai `resolved_at` baru.
- Denominator kepatuhan = tiket dengan `resolved_at` di dalam rentang laporan.
- Numerator = tiket denominator dengan `resolved_at <= due_at`.
- `breached = resolved - on_time`;
  `compliance_pct = round(on_time / resolved * 100, 2)`; `0` bila denominator 0.
- `overdue` = tiket aktif dengan `due_at < now` (tidak masuk denominator).
- Volume tiket memakai `created_at`; kepatuhan memakai `resolved_at`.
- Rata-rata resolusi = `(resolved_at - created_at)` dalam jam, 2 desimal.
- CSAT = agregat review Mongo pada `created_at` rentang; `average` 2 desimal,
  `0` bila tidak ada review.

### Rentang dan filter

- Query `from`, `to` format `YYYY-MM-DD` atau RFC3339; default 30 hari terakhir.
- Batas ditafsirkan di `APP_TIMEZONE` (default `Asia/Jakarta`), lalu disimpan
  UTC. `to` inklusif sampai akhir hari. Maksimum rentang 366 hari;
  `from > to` → `422`.
- Filter opsional: `priority`, `category_id`.
- Permission `dashboard:read` (supervisor + admin).

### `GET /dashboard/summary`

```json
{"range": {"from": "...", "to": "...", "timezone": "Asia/Jakarta"},
 "tickets": {"total": 0, "open": 0, "assigned": 0, "in_progress": 0,
             "waiting_user": 0, "resolved": 0, "closed": 0, "overdue": 0},
 "sla": {"resolved": 0, "on_time": 0, "breached": 0, "compliance_pct": 0},
 "csat": {"reviews": 0, "average": 0}}
```

### `GET /dashboard/agents`

`data` adalah array, urut `compliance_pct DESC, resolved DESC, username ASC`:

```json
[{"agent_id": 3, "username": "agen1", "assigned": 10, "resolved": 8,
  "on_time": 7, "breached": 1, "compliance_pct": 87.5,
  "avg_resolution_hours": 6.25}]
```

Hanya agen/supervisor dengan minimal satu tiket pada rentang. `assigned`
menghitung tiket yang pernah ditugaskan ke agen dan dibuat pada rentang.

### Index

`tickets (resolved_at) WHERE resolved_at IS NOT NULL`,
`tickets (due_at) WHERE status NOT IN ('RESOLVED','CLOSED')`,
`tickets (assignee_id, resolved_at) WHERE resolved_at IS NOT NULL`
(migration `000005`). Tidak ada cache di v1.

---

## 4. FR-03 safeguards — token, role, dan admin terakhir

- Migration `000006`: `users.token_version INTEGER NOT NULL DEFAULT 0`.
- Access token membawa klaim `ver`. Middleware membandingkan dengan
  `users.token_version`; beda → `401` (`TOKEN_REVOKED`).
- Naikkan `token_version` + `RevokeAllForUser` saat: role berubah, user
  dinonaktifkan, atau password direset. Respons sukses tetap memakai
  `model.User` (tanpa hash/token_version).
- **Self-protection:** admin tidak boleh mengubah role-nya sendiri atau
  menonaktifkan dirinya sendiri → `403 CANNOT_MODIFY_SELF`.
- **Last admin:** perubahan yang menyisakan nol admin aktif ditolak
  `409 LAST_ADMIN_PROTECTED`. Cek dilakukan dengan `SELECT ... FOR UPDATE`
  pada baris admin aktif agar dua request paralel tidak sama-sama lolos.
- Tidak ada hard-delete; hanya `is_active=false`.
- Setiap perubahan role/status menulis audit ke `ticket_events`? Tidak —
  audit user memakai log aplikasi terstruktur (`user.role_changed`,
  `user.deactivated`); tabel audit user terpisah tidak ditambahkan di v1.

---

## 5. F13 — Rate limiting (hardening)

### Kebijakan awal

| Scope | Limit | Identitas |
|---|---|---|
| Global authenticated | 300/menit | `user_id` |
| Global unauthenticated | 60/menit | IP |
| `POST /auth/login` | 5/menit | IP |
| `POST /auth/register` | 3/jam | IP |
| `POST /auth/refresh` | 30/menit | IP |
| Write tiket/pesan/CSAT | 60/menit | `user_id` |
| `POST /tickets/:id/messages` | 30/menit | `user_id` |
| `POST /tickets/:id/csat` | 5/menit | `user_id` |
| Baca notifikasi | 120/menit | `user_id` |

`/health` dan `/readyz` dikecualikan. Angka dapat di-override lewat env:
`RATE_LIMIT_ENABLED`, `RATE_LIMIT_GLOBAL_PER_MIN`, `RATE_LIMIT_WRITE_PER_MIN`,
`RATE_LIMIT_LOGIN_PER_MIN`.

### Backend dan perilaku

- Redis fixed-window atomik (Lua `INCR` + `PEXPIRE`) dengan key
  `rl:{policy}:{identity}:{window_start}`. Reset tepat di batas window.
- Redis error → **fail-open** + log `WARN` (ketersediaan lebih penting untuk
  aplikasi kampus; keputusan ini eksplisit, bukan lupa).
- Respons `429 RATE_LIMITED` + `Retry-After` detik + header
  `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`.
- Identitas IP hanya memakai `X-Forwarded-For` bila `TRUSTED_PROXIES` diisi;
  tanpa itu pakai `c.IP()` langsung.
- Login tetap mempertahankan limiter in-memory 5/menit sebagai lapisan kedua.

### Verifikasi

- Unit test memakai `miniredis` (atau fake store) untuk: blokir setelah N,
  reset window, header, fail-open, dan isolasi antar-user.
- Integration test memakai service Redis di CI (tambahkan service `redis:7-alpine`
  pada job `Integration Test`; tanpa Redis, test rate-limit di-skip).
- Demo: `tools/loadtest` menembak endpoint read sampai `429`, lalu tunjukkan
  `Retry-After`; catat perintah + output di PR.

---

## 6. Reservasi migrasi dan kepemilikan

| Migrasi | Isi | Pemilik |
|---|---|---|
| `000003_notifications` | notifications + index relay | Irshad |
| `000004_ticket_escalations` | tabel eskalasi | Irshad |
| `000005_dashboard_indexes` | index laporan | Pablo |
| `000006_user_token_version` | kolom token_version | Javier |

Semua migrasi sudah ditulis di PR kontrak N1-EXTENDED; fitur **tidak boleh**
menambah/mengubah migrasi. Nomor berikutnya baru boleh dipakai setelah
`000006` merged.

## 7. Acceptance minimum

- FR-10: `201` tiket saat Redis mati; retry tidak menggandakan notifikasi;
  unread count; read idempoten; user lain `404`.
- FR-11: tiket lewat `due_at` dieskalasi sekali per 24 jam; resolved diabaikan;
  prioritas tidak turun; tanpa supervisor tetap tercatat; manual hanya
  supervisor/admin.
- FR-13: denominator 0 → `0`; on-time/breached konsisten; filter + timezone;
  urutan agen; angka cocok dengan seed SQL.
- FR-03: token lama ditolak setelah role berubah; self-role/self-deactivate
  `403`; last admin `409`; tidak ada hard-delete.
- F13: `429` + header; reset; fail-open; exempt health.
