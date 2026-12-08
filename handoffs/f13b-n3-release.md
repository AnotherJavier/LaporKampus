# F13b, integrasi N3, dan rilis N4

Status: BERJALAN · Service: CI, tests, release · Diperbarui: 2026-12-08 19:05

## Sedang dikerjakan

F13a dan follow-up FR-10/11 sudah merged. Yang tersisa:

1. **F13b — CI/test hardening (Pablo).** Belum dimulai.
2. **N3 — integrasi penuh.** Menunggu F13b.
3. **N4 — hardening + rilis.** Menunggu N3.

## Status terakhir

- F13a rate limiting merged `ab7cff5` (PR #45); 4/4 check hijau di run
  `48044370324`. Redis fixed-window, fail-open, `TRUSTED_PROXIES`, header
  `X-RateLimit-*`, kode `RATE_LIMITED`.
- Follow-up FR-10/11 merged `a6d3477` (PR #44): row lock
  `FindByForUpdate` + test 4 pemanggil paralel, dan `outboxMaxAttempts` 6.
- `CHANGELOG_FIXES.md` Fix #1–#4 sudah `✅ LIVE 2026-12-08`; handoff lama
  sudah dihapus.
- `main` bersih; semua branch fitur sudah dihapus setelah squash merge.

## Keputusan penting

- Integration test rate limit memakai `REQUIRE_REDIS=1` dan **skip** tanpa
  env itu; service Redis di job `Integration Test` adalah lingkup F13b.
- Kebijakan rate limit mengikuti `docs/CONTRACTS_N1_EXTENDED.md` §5; jangan
  menambah limit baru tanpa memperbarui kontrak.
- Backoff outbox: 6 percobaan total (5 retry) agar `6h` terpakai.
- Eskalasi memakai `SELECT ... FOR UPDATE`; jangan ganti dengan unique index.

## Langkah berikutnya

1. [ ] Kirim prompt F13b ke Pablo (branch `test/pablo/ci-hardening`):
   - CI: service `mongo:7`, `redis:7-alpine`, `POSTGRES_DB=lapor_kampus_test`,
     `REQUIRE_MONGO=1`, `REQUIRE_REDIS=1`, `MONGO_URI`, `REDIS_ADDR`.
   - Guard `TRUNCATE` menolak database yang tidak berakhiran `_test`.
   - `.env.example`: `APP_TIMEZONE=Asia/Jakarta`.
   - CSAT cursor upper bound `+1µs` + test batas.
   - Coverage FR-03/09/12/13, test gap saja.
2. [ ] Setelah F13b hijau: N3 end-to-end FR-10/11/13, role matrix, demo script.
3. [ ] N4: hardening, dokumentasi rilis, tag/rilis.
4. [ ] Setelah rilis terverifikasi: entri changelog + hapus handoff ini.

## Jangan lakukan

- Jangan jalankan `make test-integration` ke DB dev sebelum guard F13b ada —
  helper lama bisa `TRUNCATE` database `lapor_kampus`.
- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menandai FR-11/FR-13 selesai penuh sebelum N3 dan rilis.
- Jangan menambah test Redis E2E tanpa service Redis di CI.
