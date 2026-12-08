# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 22:00

## Sedang dikerjakan

**Fix #5 — penerima notifikasi eskalasi.** Branch
`fix/javier/escalation-recipients`. Agen lama tidak menerima notifikasi
`ticket.escalated` karena penerima dihitung setelah reassignment ke
supervisor. Perbaikan: hitung dari tiket **sebelum** reassignment (`ticket`,
bukan `updated`). Unit test RED terbukti `[9 10 11]` vs `[3 9 10 11]`;
setelah fix unit + integrasi hijau.

**N4 — dokumentasi rilis.** Branch `docs/javier/n4-release` sudah di-push
(belum dibuat PR): README final, release notes v1.0.0, handoff. Tag `v1.0.0`
belum dibuat.

## Status terakhir

- N3 selesai: Javier `a258ed3` (PR #49), Pablo `ea7fed1` (PR #52),
  Irshad `3c5840b` (PR #51); ketiganya 4/4 check hijau.
- Fix #5 lokal: `go test ./...` lulus (app/service 24,6 dtk); integrasi
  penuh 46,0 dtk dengan Mongo/Redis; `TestSLAScanE2E` dan endpoint eskalasi
  lulus.
- PR #51 sempat mengubah ekspektasi E2E menjadi 2 penerima; sekarang
  dikembalikan ke 3 (agen + supervisor + admin) dan ditambah assert HTTP.

## Keputusan penting

- `ticket.escalated` penerima = assignee SEBELUM reassignment (agen lama) +
  seluruh supervisor aktif + admin; aktor dikecualikan. Kontrak §1
  diklarifikasi.
- Integration test wajib database berakhiran `_test` (guard F13b).
- Role matrix memakai app parsial tanpa Mongo/Redis; demo memakai stack penuh.
- Backoff outbox 6 percobaan total; eskalasi memakai `SELECT ... FOR UPDATE`.

## Langkah berikutnya

1. [ ] Verifikasi fix: integrasi 2x, demo, gofmt/vet; lalu PR + 4/4 check.
2. [ ] Merge fix; isi Deploy di `CHANGELOG_FIXES.md` Fix #5.
3. [ ] Rebase/merge branch N4; update release notes dengan Fix #5; PR 4/4.
4. [ ] Tag `v1.0.0` + GitHub Release; verifikasi lalu hapus handoff ini.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menjalankan perintah DB destruktif atau force-push.
- Jangan menutup handoff ini sebelum tag + release terverifikasi.
