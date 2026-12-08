# Tindak lanjut pasca-merge FR-10/FR-11 (PR #42)

Status: BERJALAN · Service: app/service, app/repository · Diperbarui: 2026-12-08 17:30

## Sedang dikerjakan
PR perbaikan (branch `fix/irsad/escalation-cooldown-lock`) menutup dua temuan
pasca-merge:

1. **Race cooldown eskalasi — selesai.** `EscalationService.escalate` kini
   membaca tiket lewat `Tickets.FindByForUpdate` (`SELECT ... FOR UPDATE`)
   di dalam transaksi, sebelum cek `LastEscalationAt`. Eskalasi paralel
   diserialkan: yang kedua menunggu commit lalu masuk cooldown. Test integrasi
   `TestEscalateEndpoint_DuaEskalasiParalelHanyaSatuBerhasil` (4 pemanggil,
   2 token supervisor) memverifikasi: tepat 1×200, 3×409
   `ESCALATION_COOLDOWN`, 1 baris `ticket_escalations`, `due_at` tak berubah.
2. **Backoff 6 jam — selesai.** Diputuskan **6 percobaan total (5 retry)**:
   `outboxMaxAttempts` 5 → 6 agar seluruh nilai `outboxBackoff`
   (30s, 2m, 10m, 1h, 6h) terpakai sebelum dead-letter, selaras dengan
   kontrak §1 yang memang menyebut 5 nilai backoff. Test `outbox_relay_test.go`
   dan `outbox_relay_repository_test.go` + docs (PRD, CONTRACTS_N1_EXTENDED)
   disesuaikan.

## Status terakhir
- PR #42 merged sebagai `38bc855`; 4/4 required check hijau di run
  `48038695866` (sebelum squash).
- `CHANGELOG_FIXES.md` Fix #1 dan #2 sudah ditandai `✅ LIVE 2026-12-08`.
- Handoff `worker-outbox-notifikasi-eskalasi.md` sudah dihapus sesuai kontrak.
- Role `all` + Redis mati aman: `asynq.Server.Start` dan `Scheduler.Start` tidak
  melakukan ping Redis, jadi API tetap hidup dan tiket tetap `201`; relay hanya
  gagal enqueue dan baris outbox tetap pending. Belum ada test otomatis untuk
  skenario ini.

## Keputusan penting
- Race cooldown diperbaiki dengan mengunci baris tiket di dalam transaksi
  eskalasi (mis. `FindByIDForUpdate`/method lock di `EscalationRepository`),
  bukan dengan menambah unique index yang bisa menolak eskalasi sah setelah
  24 jam.
- Jangan mengubah migrasi `000003`–`000006`; perbaikan cukup di repository,
  service, dan test.

## Langkah berikutnya
1. [ ] Push branch + buka PR; tunggu 4 check CI hijau.
2. [ ] Setelah merge: centang entri changelog jadi `✅ LIVE`, HAPUS handoff ini
   (tutup penuh — dua temuan sudah selesai dan teruji).

## Jangan lakukan
- Jangan mengandalkan `UpdateOnEscalation` sebagai pengganti row lock: guard
  `t.priority = $2` tidak bereaksi saat prioritas tujuan sama dengan asal.
- Jangan menambah test E2E Redis ke PR ini; itu bagian F13b setelah service
  Redis tersedia di CI.
- Jangan menandai FR-11 selesai sebelum test paralel di atas ada.
