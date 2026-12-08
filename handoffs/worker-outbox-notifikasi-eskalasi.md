# Outbox → notifikasi in-app + eskalasi SLA (FR-10, FR-11)

Status: BERJALAN · Service: app/service, app/repository, worker · Diperbarui: 2026-12-08

## Sedang dikerjakan
I1 + I2 tuntas di kode, menunggu commit. I3 (eskalasi SLA) belum dimulai.

## Status terakhir
- I1: relay, sender, repository (recipient/outbox-relay/notification), payload
  producer, `MessageService`, `config/queue.go`, `main.go`, `worker.go`.
- I2: `service/notification.go` (List/UnreadCount/MarkRead/MarkAllRead),
  `helper.Encode/DecodeNotificationCursor`, `helper.ParamInt64`,
  `Dependencies.Notification` terisi, 13 kasus uji lulus.
- Koreksi penerima pesan: fallback tanpa assignee = supervisor saja (kontrak §1).
- Verifikasi: `go build ./...`, `go vet ./app/...`, `gofmt -l` bersih;
  `go test ./...` hijau (service ~5,3s). Uji integrasi Redis/Postgres BELUM.
- `app/repository` tanpa test: SQL relay & notifikasi belum pernah dijalankan
  ke Postgres sungguhan; alur relay → Asynq → tabel notifikasi belum diuji E2E.
- Kontrak: `docs/CONTRACTS_N1_EXTENDED.md` §1 (FR-10) dan §2 (FR-11).

## Keputusan penting
- Penerima dihitung producer (sebelum transaksi), dibekukan di `recipient_ids`;
  relay tidak menghitung ulang.
- `MessageService` menulis outbox SETELAH Mongo sukses (tanpa transaksi lintas DB);
  gagal tulis outbox hanya di-log, respons tetap 201.
- Claim relay memakai lease `available_at = now+1m` di dalam UPDATE ... SKIP LOCKED.
- Task Asynq `TaskID = notification:send:<outbox>:<user>`; konflik ID dianggap sukses.
- `UpdateStatus` memakai satu `occurredAt` untuk payload dan `resolved_at`.

## Langkah berikutnya
1. [ ] Commit I1 + I2 (termasuk folder `handoffs/`).
2. [ ] I3 — mulai dari repository eskalasi (masih interface saja):
   - implementasi Postgres `Create`/`FindDue`/`LastAutomaticAt`/
     `FindLeastLoadedSupervisor` atas migrasi `000004`;
   - perluas `TicketTxRepos` agar memuat `Escalations` (transaksi atomik
     eskalasi + ubah prioritas/assignee);
   - konstanta `ESCALATION_COOLDOWN` di `helper/errors.go` (409);
   - service eskalasi manual + handler `sla:scan` di worker
     (`asynq.Unique(55*time.Second)`).
3. [ ] Uji integrasi dengan Redis/Postgres sungguhan (relay → Asynq → tabel
   notifikasi, lalu jalur eskalasi).

## Jangan lakukan
- Jangan menambah dependency baru ke `service.NewOutboxRelay`/`NewNotificationSender`
  tanpa memperbarui kedua `main.go` dan `worker.go` serta test fixture.
- Jangan menghitung penerima di relay: payload adalah sumber kebenaran.
- Jangan menulis outbox tiket.created sebelum baris tiket ada (butuh ID/kode).
- Jangan register grup `/notifications` dengan dep nil — `registerNotifications`
  early-return dan route diam-diam hilang.
