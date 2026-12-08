# Integrasi N3 dan rilis N4

Status: BERJALAN · Service: tests, release · Diperbarui: 2026-12-08 21:40

## Sedang dikerjakan

**N3 SELESAI** — tiga jalur merged, `main` = `3c5840b`:

| Jalur | PR | Merge | Bukti |
|---|---|---|---|
| Javier: role matrix + demo | #49 | `a258ed3` | 10 subtest; demo penuh lulus |
| Pablo: E2E HTTP notifikasi | #52 | `ea7fed1` | 8 subtest, 4,6 dtk |
| Irshad: E2E SLA scan | #51 | `3c5840b` | rantai scan→outbox→notifikasi |

**N4 sedang berjalan**: hardening + dokumentasi rilis + tag `v1.0.0`.

## Status terakhir

- CI tiga PR N3 hijau 4/4 (`48059104273`, `48075088013`, `48077667061`).
- `TestSLAScanE2E_RantaiEskalasiOtomatisSampaiNotifikasi` lulus lokal
  0,46 dtk; penerima eskalasi = assignee baru + supervisor + admin (dedupe).
- README masih menyebut "fitur direncanakan"/"boilerplate" — harus
  diperbarui sebelum rilis.
- Belum ada tag rilis maupun GitHub Release.

## Langkah berikutnya

1. [ ] Regresi N4: `go test ./... -race -shuffle=on`; integrasi 2× di
   `lapor_kampus_test`; gofmt/vet bersih.
2. [ ] Perbarui README (fitur FR-01–FR-15, status rilis, seed, demo).
3. [ ] Tulis `docs/RELEASE_NOTES_v1.0.0.md`.
4. [ ] Rapikan komentar usang "tiga penerima" di `sla_scan_e2e_test.go`.
5. [ ] PR rilis, 4/4 check hijau, merge.
6. [ ] Tag `v1.0.0` + GitHub Release; verifikasi lalu hapus handoff ini.

## Keputusan penting

- Integration test wajib database berakhiran `_test` (guard F13b).
- Role matrix memakai app parsial tanpa Mongo/Redis; demo memakai stack penuh.
- Backoff outbox 6 percobaan total; eskalasi memakai `SELECT ... FOR UPDATE`.
- Penerima `ticket.escalated` = assignee setelah reassignment + supervisor
  aktif + admin; agen lama tidak lagi pemegang tiket.

## Jangan lakukan

- Jangan mengubah migrasi `000003`–`000006`.
- Jangan menjalankan perintah DB destruktif atau force-push.
- Jangan menutup handoff ini sebelum tag + release terverifikasi.
