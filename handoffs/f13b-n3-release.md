# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 21:06

## Sedang dikerjakan

F13a, follow-up FR-10/11, dan F13b sudah merged. N3 dipecah tiga jalur paralel:

1. **Javier — role matrix + demo. SELESAI** merged `a258ed3` (PR #49);
   4/4 check hijau run `48059104273`.
2. **Irshad — E2E worker SLA. PR #51 terbuka, 4/4 check hijau run
   `48074486634`; menunggu review + merge.**
   `tests/integration/sla_scan_e2e_test.go`: `sla:scan` → eskalasi otomatis
   → outbox → notifikasi, plus idempoten, cooldown, dan tiket selesai.
3. **Pablo — E2E notifikasi HTTP (BERJALAN).**
   `tests/integration/notification_http_e2e_test.go`: isolasi antar-user,
   mark-read idempoten, read-all, unread count.

N4 menunggu jalur Irshad dan Pablo merged.

## Status terakhir

- F13a rate limiting merged `ab7cff5` (PR #45); 4/4 check hijau run
  `48044370324`.
- Follow-up FR-10/11 merged `a6d3477` (PR #44): row lock `FindByForUpdate`,
  test 4 pemanggil paralel, `outboxMaxAttempts` 6.
- F13b merged `adf5ba8` (PR #47); 4/4 check hijau run `48053332774`.
- Handoff diperbarui lewat PR #48, squash `57e7c0d`.
- N3 Javier merged `a258ed3` (PR #49): role matrix 10 subtest lulus di
  `lapor_kampus_test`; `scripts/demo.sh` lulus penuh terhadap server
  `role=all` + worker (notifikasi tiket baru 4 detik, penugasan 5 detik,
  CSAT 201/409, eskalasi HIGH + `due_at` tetap, dasbor resolved=1
  on_time=1 CSAT=5, `429` + `Retry-After` + `X-RateLimit-*`).

## Keputusan penting

- Integration test wajib database berakhiran `_test` (guard F13b). Jangan
  jalankan dengan `.env` yang menunjuk DB dev.
- Role matrix memakai app parsial tanpa Mongo/Redis: route pesan/CSAT tidak
  dirakit, rate limiter nil (fail-open), dashboard CSAT nil.
- Demo memakai eskalasi manual; `sla:scan` otomatis diuji Irshad.
- Backoff outbox 6 percobaan total; eskalasi memakai `SELECT ... FOR UPDATE`.
- Penerima eskalasi = assignee SETELAH reassignment (supervisor baru) +
  seluruh supervisor aktif + seluruh admin. Agen lama bukan pemegang tiket,
  jadi bukan penerima; ini perilaku kode, bukan bug guard.

## Langkah berikutnya

1. [x] Merge PR role matrix + demo Javier (`a258ed3`).
2. [ ] Irshad: review + merge PR #51 (`test/irshad/n3-sla-scan-e2e`,
   commit `5a224ca`). Sudah hijau, tinggal merge.
3. [ ] Pablo push PR `test/pablo/n3-notification-http-e2e`; review + merge.
4. [ ] Setelah ketiganya merged: N4 hardening, dokumentasi rilis, tag.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menandai FR-11/FR-13 selesai penuh sebelum N3 dan rilis.
- Jangan menambah helper generik di `tests/integration/` tanpa prefiks topik;
  jalur N3 menulis berkas berbeda agar tidak bentrok saat squash merge.
