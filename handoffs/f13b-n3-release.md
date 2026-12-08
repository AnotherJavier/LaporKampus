# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 19:20

## Sedang dikerjakan

F13a, follow-up FR-10/11, dan F13b sudah merged. N3 dipecah tiga jalur paralel:

1. **Javier — role matrix + demo.** `tests/integration/role_matrix_test.go`,
   `scripts/demo.sh`, `docs/DEMO_N3.md`, target `make demo`/`make seed`.
2. **Irshad — E2E worker SLA.** `tests/integration/sla_scan_e2e_test.go`:
   `sla:scan` → eskalasi otomatis → outbox → notifikasi, plus cooldown dan
   tiket selesai.
3. **Pablo — E2E notifikasi HTTP.** `tests/integration/notification_http_e2e_test.go`:
   isolasi antar-user, mark-read idempoten, read-all, unread count.

N4 menunggu ketiga jalur N3 merged.

## Status terakhir

- F13a rate limiting merged `ab7cff5` (PR #45); 4/4 check hijau run
  `48044370324`.
- Follow-up FR-10/11 merged `a6d3477` (PR #44): row lock `FindByForUpdate`,
  test 4 pemanggil paralel, `outboxMaxAttempts` 6.
- F13b merged `adf5ba8` (PR #47); 4/4 check hijau run `48053332774`.
- Handoff diperbarui lewat PR #48, squash `57e7c0d`.
- Role matrix Javier lulus lokal di `lapor_kampus_test` (10 subtest):
  read own/all, 404 tiket asing, assign, transisi status, eskalasi + cooldown,
  dasbor, kategori/user admin, isolasi notifikasi.
- Demo `scripts/demo.sh` lulus penuh terhadap server role=all + worker di
  port 3100 memakai `lapor_kampus_test`: notifikasi tiket baru 4 detik,
  penugasan 5 detik, CSAT 201/409, eskalasi HIGH + `due_at` tetap, dasbor
  resolved=1 on_time=1 CSAT=5, `429` + `Retry-After` + `X-RateLimit-*`.

## Keputusan penting

- Integration test wajib database berakhiran `_test` (guard F13b). Jangan
  jalankan dengan `.env` yang menunjuk DB dev.
- Role matrix memakai app parsial tanpa Mongo/Redis: route pesan/CSAT tidak
  dirakit, rate limiter nil (fail-open), dashboard CSAT nil.
- Demo memakai eskalasi manual; `sla:scan` otomatis diuji Irshad.
- Backoff outbox 6 percobaan total; eskalasi memakai `SELECT ... FOR UPDATE`.

## Langkah berikutnya

1. [ ] Merge PR role matrix + demo Javier; 4/4 check hijau.
2. [ ] Kirim prompt N3 Irshad dan Pablo; mereka PR terpisah ke `main`.
3. [ ] Setelah ketiganya merged: N4 hardening, dokumentasi rilis, tag.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menandai FR-11/FR-13 selesai penuh sebelum N3 dan rilis.
- Jangan menambah helper generik di `tests/integration/` tanpa prefiks topik;
  tiga jalur N3 menulis berkas berbeda agar tidak bentrok saat squash merge.
