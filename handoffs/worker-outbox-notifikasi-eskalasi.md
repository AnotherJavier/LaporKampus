# Outbox → notifikasi in-app + eskalasi SLA (FR-10, FR-11)

Status: DITUNDA (merge PR #42) · Service: app/service, app/repository, worker · Diperbarui: 2026-12-08 18:55

## Sedang dikerjakan
Tak ada lagi. I1–I3 selesai, terverifikasi, di-commit, dan PR sudah dibuka:
https://github.com/AnotherJavier/LaporKampus/pull/42
(41 file, +4717/−90). Bentrok dengan dashboard FR-13 (#41) yang ter-merge ke
main sudah diatasi lewat merge commit `c97a4fe`.

## Status terakhir
- CI penuh lulus di run `48038095495` (setelah merge): `Lint, Vet, Test & Build`
  (termasuk `go test -race -shuffle=on`), `golangci-lint`, `govulncheck`,
  dan `Integration Test` — semua hijau.
- Temuan lint dari run sebelumnya (S1021 × 3 di `escalation_test.go`,
  G115 int→int32 di `recipient_repository.go`) diperbaiki di commit `2a57ae4`.
- Uji lokal (di mesin, tanpa `gcc` sehingga `-race` hanya jalan di CI):
  `go test ./...` hijau, `go vet ./...` bersih,
  `go test -tags=integration ./tests/integration/` hijau.
- Bug Asynq opsi di `NewTask` sudah diperbaiki; lihat Fix #2 `CHANGELOG_FIXES.md`.
- I1: relay, sender, repository (recipient/outbox-relay/notification), payload
  producer, `MessageService`, `config/queue.go`, `main.go`, `worker.go`.
- I2: `service/notification.go` (List/UnreadCount/MarkRead/MarkAllRead),
  `helper.Encode/DecodeNotificationCursor`, `helper.ParamInt64`.
- I3: `service/escalation.go` (manual `POST /tickets/:id/escalate` + `HandleScan`),
  repository eskalasi, `Dependencies.Escalation`, scheduler Asynq `sla:scan`
  unique 55s, `helper.CodeEscalationCooldown` (409), dan
  `UpdateOnEscalation` (guard prioritas + status, ganti assignee hanya bila
  pemegang bukan supervisor).
- Uji (2026-12-08): 12 relay + 5 sender + 4 fan-out (unit), 3 endpoint + 5
  repository eskalasi + 1 rollback atomik + 6 repository notification/outbox
  (integrasi), 1 E2E relay→Asynq→notifications (skip tanpa `REQUIRE_REDIS`).
  `go test ./...` hijau (166 unit `app/service`);
  `go test -tags=integration ./tests/integration/` hijau (40, ±15 s).
- Bug ditemukan & diperbaiki di sesi ini: opsi Asynq (`Queue`, `TaskID`,
  `MaxRetry`) sebelumnya diberikan ke `asynq.NewTask` (yang tidak menerima
  opsi) sehingga diabaikan; kini dipindah ke `Enqueue`.
- Kontrak: `docs/CONTRACTS_N1_EXTENDED.md` §1 (FR-10) dan §2 (FR-11).

## Keputusan penting
- Penerima dihitung producer, dibekukan di `recipient_ids` payload.
- Claim relay memakai lease `available_at = now+1m` di `UPDATE ... SKIP LOCKED`.
- `TaskID = notification:send:<outbox>:<user>`; konflik ID dianggap sukses.
- Prioritas eskalasi: request dipakai apa adanya, ditolak turun ke bawah
  prioritas saat ini; auto-increment hanya bila request tak menyertakan prioritas.
- Uji E2E pakai `asynq.NewServer` sungguhan (bukan mock) — `REQUIRE_REDIS=1`.

## Langkah berikutnya
1. [ ] Tunggu review/merge PR #42.
2. [ ] Setelah merge: hapus file handoff ini (perhatikan catatan di `docs/CONTRACTS_N1_EXTENDED.md`).

## Jangan lakukan
- Jangan menambah dependency baru ke `NewOutboxRelay`/`NewNotificationSender`/
  `NewEscalationService` tanpa memperbarui `main.go`, `worker.go`, dan fixture uji.
- Jangan menghitung penerima di relay: payload adalah sumber kebenaran.
- Jangan register opsi Asynq di `asynq.NewTask`; hanya `Enqueue` yang menerimanya.
- Uji E2E butuh Redis (env `REDIS_ADDR`/`REDIS_DB`); tanpa `REQUIRE_REDIS`
  uji dilewati, bukan gagal.
