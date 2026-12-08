# Tindak lanjut pasca-merge FR-10/FR-11 (PR #42)

Status: BERJALAN · Service: app/service, app/repository · Diperbarui: 2026-12-08 18:45

## Sedang dikerjakan
PR #44 (`fix/irsad/escalation-cooldown-lock`, commit `eac0d71`) menutup dua
temuan pasca-merge. **Kode selesai dan sudah di-push; menunggu CI + merge.**

1. **Race cooldown eskalasi — Fix #3.** `EscalationService.escalate` membaca
   tiket lewat `Tickets.FindByForUpdate` (`SELECT ... FOR UPDATE`) di dalam
   transaksi, sebelum cek `LastEscalationAt`. Test integrasi
   `TestEscalateEndpoint_DuaEskalasiParalelHanyaSatuBerhasil` (4 pemanggil,
   2 token supervisor) memverifikasi: tepat 1×200, 3×409
   `ESCALATION_COOLDOWN`, 1 baris `ticket_escalations`, `due_at` tak berubah.
2. **Backoff 6 jam — Fix #4.** `outboxMaxAttempts` 5 → 6 (6 percobaan total,
   5 retry) agar seluruh nilai `outboxBackoff` (30s, 2m, 10m, 1h, 6h) terpakai
   sebelum dead-letter; PRD + kontrak §1 diselaraskan.

## Status terakhir
- PR #42 merged sebagai `38bc855`; 4/4 required check hijau di run
  `48038695866`.
- `CHANGELOG_FIXES.md` Fix #1 dan #2 sudah `✅ LIVE 2026-12-08`.
- Handoff `worker-outbox-notifikasi-eskalasi.md` sudah dihapus.
- PR #44 dibuka; 4 check CI (Integration Test, Lint/Vet/Test/Build,
  golangci-lint, govulncheck) masih pending.
- Verifikasi lokal: `go build`, `gofmt`, `go vet` (unit + integration tags),
  `go test ./...`, dan `go test -tags=integration ./tests/integration/`
  semuanya hijau (13,5 dtk, PostgreSQL lokal port 5433).
- `-race` dan `golangci-lint` tidak tersedia lokal — hanya lewat CI.

## Keputusan penting
- Lock memakai method baru `TicketRepository.FindByForUpdate` (bukan method
  di `EscalationRepository`), karena jalur eskalasi sudah membaca tiket dari
  `Tickets`; menambah method di repo eskalasi akan menduplikasi pembacaan.
- Jangan menambah unique index cooldown: akan menolak eskalasi sah setelah
  24 jam (sistem) atau 1 jam (manual).
- Jangan mengubah migrasi `000003`–`000006`.

## Langkah berikutnya
1. [ ] Tunggu 4 check CI PR #44 hijau.
2. [ ] Merge PR #44.
3. [ ] Setelah merge: ubah Deploy Fix #3 & #4 jadi `✅ LIVE <tanggal>` +
   bukti run CI, HAPUS handoff ini.

## Jangan lakukan
- Jangan mengandalkan `UpdateOnEscalation` sebagai pengganti row lock: guard
  `t.priority = $2` tidak bereaksi saat prioritas tujuan sama dengan asal.
- Jangan menambah test E2E Redis ke PR ini; itu bagian F13b.
- Jangan menandai Fix #3/#4 LIVE sebelum PR #44 merged dan CI hijau.
- Jangan ubah kembali `outboxMaxAttempts` ke 5 tanpa membuang nilai backoff
  terakhir — lima nilai backoff butuh enam percobaan.
