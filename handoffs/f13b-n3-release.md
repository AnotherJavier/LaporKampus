# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 22:30

## Sedang dikerjakan

**N4 — dokumentasi rilis.** Branch `docs/javier/n4-release` sudah digabung
dengan `main` terbaru dan memuat README final, release notes v1.0.0 (termasuk
Fix #5), changelog, dan handoff ini. Belum dibuat PR; tag `v1.0.0` belum ada.

## Status terakhir

- N3 selesai: Javier `a258ed3` (PR #49), Pablo `ea7fed1` (PR #52),
  Irshad `3c5840b` (PR #51); ketiganya 4/4 check hijau.
- Fix #5 merged: PR #53 squash `5b3cef8`; 4/4 check hijau run
  `48087463346`. Unit + integrasi penuh lulus sebelum merge
  (`app/service` 24,6 dtk; integrasi 46,0 dtk).
- PR #51 sempat mengubah ekspektasi E2E menjadi 2 penerima; sekarang
  dikembalikan ke 3 (agen lama + supervisor + admin) dan ditambah assert HTTP.
- CHANGELOG_FIXES Fix #5 sudah `✅ LIVE 2026-12-08`; release notes kini
  menyebut lima perbaikan.

## Keputusan penting

- `ticket.escalated` penerima = assignee SEBELUM reassignment (agen lama) +
  seluruh supervisor aktif + admin; aktor dikecualikan. Kontrak §1
  diklarifikasi.
- Integration test wajib database berakhiran `_test` (guard F13b).
- Role matrix memakai app parsial tanpa Mongo/Redis; demo memakai stack penuh.
- Backoff outbox 6 percobaan total; eskalasi memakai `SELECT ... FOR UPDATE`.

## Langkah berikutnya

1. [ ] Commit + push `docs/javier/n4-release`; buka PR; tunggu 4/4 check.
2. [ ] Squash merge; tag annotated `v1.0.0` di `main`; push tag.
3. [ ] Buat GitHub Release dari `docs/RELEASE_NOTES_v1.0.0.md`.
4. [ ] Verifikasi tag/release; hapus handoff ini lewat PR docs lanjutan.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menjalankan perintah DB destruktif atau force-push.
- Jangan menutup handoff ini sebelum tag + release terverifikasi.
