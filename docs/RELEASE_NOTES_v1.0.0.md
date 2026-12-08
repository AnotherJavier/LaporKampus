# Catatan Rilis — LaporKampus v1.0.0

Tanggal: 2026-12-08 · Status: rilis stabil pertama

## Ringkasan

LaporKampus v1.0.0 menyelesaikan seluruh kebutuhan fungsional FR-01 sampai
FR-15: autentikasi dan RBAC, pengelolaan pengguna/kategori, tiket dan SLA,
penugasan dengan kuota agen, transisi status tervalidasi, utas pesan,
notifikasi in-app asinkron, eskalasi otomatis/manual, CSAT, dasbor kepatuhan
SLA, audit tiket, serta health/readiness.

## Fitur

| Area | FR | Ringkasan |
|---|---|---|
| Autentikasi | FR-01, FR-02 | Registrasi tervalidasi; login, refresh rotation, logout, `me`; access 15 menit, refresh 7 hari |
| Pengguna & peran | FR-03 | CRUD admin, 4 peran, proteksi admin terakhir, `token_version` mencabut token lama |
| Kategori & SLA | FR-04 | CRUD kategori, `sla_hours` 1..720, soft disable |
| Tiket | FR-05, FR-06 | Kode unik, `due_at` dari SLA, paginasi kursor, filter status/kategori/assignee |
| Penugasan | FR-07 | Kuota agen aktif, update bersyarat atomik, penguncian baris |
| Status & audit | FR-08, FR-14 | Matriks transisi per peran; `ticket_events` mencatat pelaku dan dari→ke |
| Pesan | FR-09 | Utas di MongoDB, akses pemilik/agen terkait, metadata lampiran |
| Notifikasi | FR-10 | Outbox transaksional → relay → Asynq → worker, idempoten per `(outbox_id,user_id)` |
| SLA & eskalasi | FR-11 | Pemindaian tiap menit + eskalasi manual, cooldown, prioritas maksimum `URGENT`, `due_at` tetap |
| CSAT | FR-12 | Satu review per tiket `RESOLVED`, skor 1..5 |
| Dasbor | FR-13 | Ringkasan status, kepatuhan SLA, rata-rata CSAT, kinerja agen |
| Operasional | FR-15 | `/health`, `/readyz`, migrasi, Docker, CI 4 check wajib |

## Perbaikan penting

Lima bug produksi ditemukan dan diperbaiki selama pengembangan; rincian
lengkap ada di [CHANGELOG_FIXES.md](../CHANGELOG_FIXES.md).

| Fix | Ringkasan |
|---|---|
| #1 | Permintaan prioritas turun tidak lagi berubah menjadi kenaikan otomatis |
| #2 | Opsi Asynq (`Queue`, `TaskID`, `MaxRetry`) diberikan ke `Enqueue`, bukan `NewTask` |
| #3 | Eskalasi memakai `SELECT ... FOR UPDATE` sehingga dua eskalasi paralel tidak lolos cooldown |
| #4 | Outbox memakai 6 percobaan total agar selang backoff 6 jam benar-benar terpakai |
| #5 | Agen lama tetap menerima notifikasi eskalasi meskipun tiket sudah diambil alih supervisor |

## Verifikasi rilis

- **CI wajib 4/4**: `Lint, Vet, Test & Build`, `golangci-lint`,
  `govulncheck`, `Integration Test`.
- **Unit test** dijalankan dengan `-race -shuffle=on`.
- **Integration test** memakai service PostgreSQL, MongoDB, dan Redis di CI;
  database lokal wajib berakhiran `_test` (guard menolak database dev).
- **N3 — matriks peran**: 10 subtest untuk empat peran, kepemilikan tiket,
  assign, transisi status, eskalasi + cooldown, dasbor, admin-only, dan
  isolasi notifikasi.
- **N3 — notifikasi HTTP**: 7 subtest untuk isolasi antar-user, anti-leak
  `404`, validasi query, paginasi keyset, mark-read idempoten, dan read-all.
- **N3 — rantai SLA**: `sla:scan` → eskalasi otomatis → outbox → relay →
  `notification:send` → baris notifikasi, termasuk idempoten, cooldown, dan
  tiket `RESOLVED` yang dilewati. Penerima `ticket.escalated` mencakup agen
  lama, supervisor, dan admin (dengan dedupe dan pengecualian aktor).
- **Demo end-to-end** (`make demo`): notifikasi tiket baru dan penugasan
  sampai dalam hitungan detik, CSAT `201`/`409`, eskalasi `HIGH` tanpa
  mengubah `due_at`, dasbor menghitung resolved/on-time/CSAT, dan login
  berlebih dijawab `429` dengan `Retry-After` + `X-RateLimit-*`.
- **Coverage** `app/service`: 91,6% pada regresi lokal sebelum rilis.

## Menjalankan rilis ini

```bash
cp .env.example .env
openssl rand -hex 32          # isi JWT_SECRET
make up
make migrate-up
make run                      # API + worker
```

Buat admin awal di terminal lain:

```bash
SEED_ADMIN_USERNAME=admin \
SEED_ADMIN_EMAIL=admin@kampus.ac.id \
SEED_ADMIN_PASSWORD=Admin12345 \
make seed
```

Panduan lengkap dan demo: [README.md](../README.md) dan
[DEMO_N3.md](DEMO_N3.md).

## Catatan operasional

- Worker harus berjalan agar notifikasi dan pemindaian SLA diproses.
  `make run` menjalankan API + worker; `make run-api` saja tidak cukup.
- Saat Redis mati, pembuatan tiket tetap `201`; baris outbox tertunda dan
  di-retry dengan backoff `30s, 2m, 10m, 1h, 6h`, lalu dead-letter setelah
  6 percobaan.
- Rate limiter bersifat fail-open bila Redis tidak tersedia. Respons `429`
  memakai kode `RATE_LIMITED` dan menyertakan `Retry-After` serta
  `X-RateLimit-*`; `TOO_MANY_REQUESTS` dipertahankan untuk kompatibilitas.
- Rentang dasbor memakai `APP_TIMEZONE` (bawaan `Asia/Jakarta`), maksimum
  366 hari, dan bawaan 30 hari.
- Gunakan `TRUSTED_PROXIES` bila API berada di belakang reverse proxy agar
  rate limit per IP memakai alamat klien yang benar.

## Batasan yang diketahui

- Lampiran pesan baru berupa metadata (nama, URL, MIME, ukuran); unggah
  berkas biner belum termasuk lingkup rilis ini.
- Notifikasi hanya in-app; belum ada pengiriman email.
- Audit tiket tersimpan di `ticket_events`, tetapi belum ada endpoint khusus
  untuk menampilkan riwayat audit kepada pengguna.

## Lisensi

MIT — lihat [LICENSE](../LICENSE).
