# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 18:57

## Sedang dikerjakan

F13a, follow-up FR-10/11, dan F13b sudah merged. Yang tersisa:

1. **N3 — integrasi penuh.** Menunggu perintah user; F13b sudah selesai.
2. **N4 — hardening + rilis.** Menunggu N3.

## Status terakhir

- F13a rate limiting merged `ab7cff5` (PR #45); 4/4 check hijau di run
  `48044370324`. Redis fixed-window, fail-open, `TRUSTED_PROXIES`, header
  `X-RateLimit-*`, kode `RATE_LIMITED`.
- Follow-up FR-10/11 merged `a6d3477` (PR #44): row lock
  `FindByForUpdate` + test 4 pemanggil paralel, dan `outboxMaxAttempts` 6.
- F13b CI/test hardening merged `adf5ba8` (PR #47); 4/4 check hijau di run
  `48053332774`. Isi: service `mongo:7` + `redis:7-alpine` di job Integration
  Test, `DB_NAME=lapor_kampus_test`, `REQUIRE_MONGO/REDIS=1`, guard
  `TRUNCATE` menolak DB non-`_test` (override
  `ALLOW_NON_TEST_DB_TRUNCATE=1`), `APP_TIMEZONE` di `.env.example`, CSAT
  upper bound `+1µs`, coverage `app/service` 92,7%.
- `CHANGELOG_FIXES.md` Fix #1–#4 sudah `✅ LIVE 2026-12-08`; handoff lama
  sudah dihapus.
- `main` bersih; semua branch fitur sudah dihapus setelah squash merge.

## Keputusan penting

- Integration test sekarang wajib memakai database berakhiran `_test`; CI
  memakai `lapor_kampus_test`. Jangan jalankan `make test-integration`
  dengan `.env` yang menunjuk DB dev.
- Service Redis tersedia di CI, jadi test rate limit `REQUIRE_REDIS=1` ikut
  berjalan — bukan skip lagi.
- Kebijakan rate limit mengikuti `docs/CONTRACTS_N1_EXTENDED.md` §5; jangan
  menambah limit baru tanpa memperbarui kontrak.
- Backoff outbox: 6 percobaan total (5 retry) agar `6h` terpakai.
- Eskalasi memakai `SELECT ... FOR UPDATE`; jangan ganti dengan unique index.

## Langkah berikutnya

1. [ ] N3: end-to-end FR-10/11/13, role matrix, demo script — jalankan di
   atas `main` terbaru dan push sebagai PR.
2. [ ] N4: hardening, dokumentasi rilis, tag/rilis.
3. [ ] Setelah rilis terverifikasi: entri changelog + hapus handoff ini.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menandai FR-11/FR-13 selesai penuh sebelum N3 dan rilis.
- Jangan menambah test Redis E2E tanpa service Redis di CI — sekarang
  service-nya sudah ada, jadi test baru boleh langsung memakai
  `REQUIRE_REDIS=1`.
