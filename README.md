# LaporKampus

Sistem helpdesk tiket layanan akademik kampus: mahasiswa membuka tiket,
agen menangani sesuai SLA, supervisor memantau beban kerja dan eskalasi,
admin mengelola pengguna dan kebijakan layanan.

Dibangun dengan Go, Fiber, PostgreSQL, MongoDB, dan Redis (Asynq), mengikuti
arsitektur berlapis yang dipakai pada modul praktikum.

## Status rilis

**v1.0.0 — 2026-12-08.** Seluruh kebutuhan fungsional FR-01 sampai FR-15
sudah diimplementasikan dan diuji. Empat check CI wajib hijau:
`Lint, Vet, Test & Build`, `golangci-lint`, `govulncheck`, dan
`Integration Test`.

Rincian perubahan: [docs/RELEASE_NOTES_v1.0.0.md](docs/RELEASE_NOTES_v1.0.0.md).
Riwayat perbaikan: [CHANGELOG_FIXES.md](CHANGELOG_FIXES.md).

## Fitur

| Kode | Kemampuan |
|---|---|
| FR-01 | Registrasi dengan validasi email dan kekuatan password |
| FR-02 | Login, refresh, logout, dan `GET /auth/me` (access 15 menit, refresh 7 hari) |
| FR-03 | Admin mengelola pengguna, peran, dan status aktif; proteksi admin terakhir + `token_version` |
| FR-04 | Admin mengelola kategori dan kebijakan SLA (`sla_hours` 1..720) |
| FR-05 | Buat tiket dengan kode unik dan `due_at` dari SLA kategori |
| FR-06 | Daftar dan detail tiket dengan paginasi kursor dan filter |
| FR-07 | Penugasan tiket dengan kuota agen dan penguncian baris |
| FR-08 | Transisi status tervalidasi per peran, tercatat di audit |
| FR-09 | Utas pesan di MongoDB dengan metadata lampiran |
| FR-10 | Notifikasi in-app asinkron lewat outbox → Asynq → worker, idempoten |
| FR-11 | Pemantauan SLA dan eskalasi otomatis/manual dengan cooldown |
| FR-12 | CSAT satu kali per tiket setelah `RESOLVED` |
| FR-13 | Dasbor ringkasan, kepatuhan SLA, dan kinerja agen |
| FR-14 | Audit perubahan tiket: pelaku, waktu, status dari→ke |
| FR-15 | Health, readiness, migrasi, Docker, dan CI |

## Arsitektur singkat

```
HTTP (Fiber) → service (use case + handler) → repository
                         │
                         ├── PostgreSQL : pengguna, tiket, kategori, outbox, notifikasi
                         ├── MongoDB    : utas pesan tiket
                         └── Redis      : queue Asynq + rate limiter
worker.go : notification:send, sla:scan, relay outbox tiap 5 detik
```

Detail: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Prasyarat

- Go 1.26+
- Docker + Docker Compose
- (opsional) `golangci-lint`, `govulncheck`, `golang-migrate`
- `curl` dan `jq` untuk menjalankan demo

> Port host sengaja digeser agar tidak bentrok dengan instalasi lokal:
> Postgres `5433`, MongoDB `27018`, Redis `6380`. Di dalam jaringan Docker
> aplikasi tetap memakai port bawaannya (`5432`, `27017`, `6379`).

## Mulai cepat

```bash
git clone https://github.com/AnotherJavier/LaporKampus.git
cd LaporKampus

cp .env.example .env
# isi JWT_SECRET minimal 32 karakter:
#   openssl rand -hex 32

make up            # Postgres, Mongo, Redis
make migrate-up    # terapkan skema
make run           # API + worker (role=all)
```

Di terminal lain, buat admin awal:

```bash
SEED_ADMIN_USERNAME=admin \
SEED_ADMIN_EMAIL=admin@kampus.ac.id \
SEED_ADMIN_PASSWORD=Admin12345 \
make seed
```

Uji kesiapan:

```bash
curl -s localhost:3000/api/v1/health | jq
curl -s localhost:3000/api/v1/readyz | jq

curl -s -X POST localhost:3000/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"Admin12345"}' | jq
```

Menjalankan terpisah:

```bash
make run-api       # APP_ROLE=api
make run-worker    # APP_ROLE=worker
```

Seluruh stack di dalam Docker:

```bash
make app-up        # profil "app": infra + api + worker
make app-down
```

## Demo end-to-end

Setelah admin di-seed dan server + worker berjalan:

```bash
make demo
```

Demo memverifikasi alur nyata FR-10/11/13: outbox → notifikasi, penugasan,
pesan, siklus status sampai `RESOLVED`, CSAT, eskalasi manual + cooldown,
dasbor SLA, dan rate limit login. Panduan lengkap:
[docs/DEMO_N3.md](docs/DEMO_N3.md).

## Endpoint

Semua endpoint memakai prefiks `/api/v1`.

| Method | Path | Akses / keterangan |
|---|---|---|
| GET | `/health` | publik, liveness |
| GET | `/readyz` | publik, Postgres + Mongo |
| POST | `/auth/register` | publik, membuat mahasiswa |
| POST | `/auth/login` | publik, rate limit per IP |
| POST | `/auth/refresh` | publik, rotasi refresh token |
| POST | `/auth/logout` | bearer token |
| GET | `/auth/me` | bearer token |
| GET | `/categories` | semua peran |
| POST/PUT/PATCH/DELETE | `/categories`, `/categories/:id` | admin |
| GET | `/users`, `/users/:id` | admin |
| POST/PUT/PATCH | `/users`, `/users/:id` | admin |
| PATCH | `/users/:id/role`, `/users/:id/active` | admin |
| GET | `/tickets` | semua peran; mahasiswa hanya miliknya |
| POST | `/tickets` | mahasiswa |
| GET | `/tickets/:id` | pemilik, agen, supervisor, admin |
| POST | `/tickets/:id/assign` | agen, supervisor, admin |
| PATCH | `/tickets/:id/status` | mengikuti matriks transisi per peran |
| POST | `/tickets/:id/escalate` | supervisor, admin |
| GET/POST | `/tickets/:id/messages` | pemilik tiket dan agen terkait |
| POST | `/tickets/:id/csat` | pemohon, sekali per tiket |
| GET | `/notifications` | bearer token, hanya milik sendiri |
| GET | `/notifications/unread-count` | bearer token |
| POST | `/notifications/:id/read` | idempoten |
| POST | `/notifications/read-all` | bearer token |
| GET | `/dashboard/summary`, `/dashboard/agents` | supervisor, admin |

Respons selalu berbentuk:

```json
{ "success": true, "message": "...", "data": {} }
```

Error:

```json
{
  "success": false,
  "code": "NOT_FOUND",
  "message": "endpoint tidak ditemukan",
  "request_id": "..."
}
```

## Perintah

```bash
make help           # daftar target
make run            # api + worker
make run-api        # hanya HTTP API
make run-worker     # hanya worker
make seed           # admin awal dari SEED_ADMIN_*
make demo           # demo end-to-end FR-10/11/13

make test           # unit test
make test-race      # unit test + race detector
make test-integration  # butuh DB *_test + Mongo/Redis
make cover          # coverage.html
make lint           # golangci-lint
make vet            # go vet
make vuln           # govulncheck
make build          # bin/lapor-kampus (version, commit, date)

make migrate-up     # terapkan migrasi
make migrate-down   # batalkan satu migrasi
make migrate-create NAME=nama_migrasi
```

Integration test menolak database yang namanya tidak berakhiran `_test`.
Siapkan `lapor_kampus_test` dan jalankan dengan `DB_NAME=lapor_kampus_test`.

## Struktur

```
app/
  model/         entitas + DTO + tipe bersama
  repository/    kontrak & implementasi akses data, TxManager
  service/       use case + handler Fiber (tanpa controller terpisah)
config/          env, logger, perakitan Fiber, queue
database/        pool PostgreSQL, client MongoDB
docs/            arsitektur, PRD, kontrak, demo, release notes
helper/          response, error, JWT, keamanan, validasi, cursor
middleware/      request id, recover, CORS, auth, authz, rate limit
migrations/      SQL golang-migrate
route/           pemetaan URL
scripts/         demo end-to-end
tests/           uji integrasi (build tag `integration`)
tools/           seed, loadtest, redeliver
main.go          composition root + graceful shutdown
worker.go        server Asynq + scheduler SLA
```

## Dokumentasi

- [docs/PRD.md](docs/PRD.md) — kebutuhan produk dan kontrak API.
- [docs/CONTRACTS_N1_EXTENDED.md](docs/CONTRACTS_N1_EXTENDED.md) — kontrak FR-10/11/13 dan pengamanan FR-03.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — arsitektur dan keputusan teknis.
- [docs/DEMO_N3.md](docs/DEMO_N3.md) — panduan demo.
- [docs/RELEASE_NOTES_v1.0.0.md](docs/RELEASE_NOTES_v1.0.0.md) — catatan rilis.
- [docs/WORKFLOW.md](docs/WORKFLOW.md) — alur kerja tim.

## Lisensi

MIT — lihat [LICENSE](LICENSE).
