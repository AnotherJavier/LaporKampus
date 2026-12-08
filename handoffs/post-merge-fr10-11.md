# Tindak lanjut pasca-merge FR-10/FR-11 (PR #42)

Status: BERJALAN · Service: app/service, app/repository · Diperbarui: 2026-12-08 17:30

## Sedang dikerjakan
Review pasca-merge `38bc855` (PR #42). Dua temuan yang belum ditutup:

1. **Race cooldown eskalasi.** `EscalationService.escalate` membaca tiket dengan
   `FindByID` tanpa `FOR UPDATE`, lalu mengecek `LastEscalationAt`. Dua request
   manual paralel pada tiket yang prioritasnya tidak berubah (mis. sudah
   `URGENT`, atau request memilih prioritas sama/turun) bisa sama-sama lolos
   cooldown dan menulis dua baris `ticket_escalations`. Guard optimistis
   `UpdateOnEscalation` hanya menolong bila prioritas benar-benar berubah.
2. **Backoff 6 jam tidak pernah tercapai.** `outboxMaxAttempts = 5` dan
   dead-letter saat `Attempts+1 >= 5`; urutan yang benar-benar dipakai hanya
   30s, 2m, 10m, 1h. Nilai 6h ada di array tetapi tidak pernah dipakai.
   Kontrak/PRD menyebut lima nilai backoff lalu dead-letter setelah 5 percobaan
   — perlu diputuskan: 6 total percobaan (5 retry) atau hapus 6h dari kontrak.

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
1. [ ] Tambah row lock tiket di jalur eskalasi + test integrasi dua eskalasi
   manual paralel pada tiket `URGENT`: tepat satu sukses, satu
   `409 ESCALATION_COOLDOWN`, satu baris `ticket_escalations`, `due_at` tetap.
2. [ ] Putuskan semantik backoff (6 total percobaan vs 5) dan selaraskan
   `outboxMaxAttempts`, `outboxBackoff`, test, PRD/kontrak, serta PR body.
3. [ ] Setelah dua item di atas hijau, tutup handoff ini.

## Jangan lakukan
- Jangan mengandalkan `UpdateOnEscalation` sebagai pengganti row lock: guard
  `t.priority = $2` tidak bereaksi saat prioritas tujuan sama dengan asal.
- Jangan menambah test E2E Redis ke PR ini; itu bagian F13b setelah service
  Redis tersedia di CI.
- Jangan menandai FR-11 selesai sebelum test paralel di atas ada.
