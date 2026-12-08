# CHANGELOG_FIXES — lapor-kampus

Riwayat perbaikan bug yang SUDAH TERVERIFIKASI (terbaru → terlama).
Pekerjaan yang masih berjalan ada di `handoffs/`; pengetahuan selesai ada di `docs/`.

---

### Fix #5 — Eskalasi Menjatuhkan Agen Lama dari Penerima Notifikasi: Penerima Dihitung Setelah Reassignment

| Field | Keterangan |
|---|---|
| Tanggal | 2026-12-08 |
| File | `app/service/escalation.go`, `app/service/escalation_test.go`, `tests/integration/sla_scan_e2e_test.go`, `tests/integration/escalation_endpoint_test.go`, `docs/CONTRACTS_N1_EXTENDED.md` |
| Masalah | Saat tiket `ASSIGNED` ke agen dieskalasi, `recipient_ids` pada outbox `ticket.escalated` hanya berisi supervisor dan admin. Agen yang pekerjaannya diambil alih tidak menerima notifikasi. Pada eskalasi manual oleh satu-satunya supervisor, daftar penerima bahkan bisa kosong karena aktor dikecualikan. |
| Akar | `EscalationService.escalate` memanggil `escalationRecipients(ctx, updated, actorID)` setelah `UpdateOnEscalation`. `updated.AssigneeID` sudah berisi supervisor tujuan, sehingga kelompok "assignee" tidak lagi memuat agen lama. Unit test yang ada tidak menangkapnya karena fake `FindLeastLoadedSupervisor` mengembalikan `ErrNotFound` (tidak ada reassignment); test E2E sempat diubah ekspektasinya menjadi `[supervisor, admin]` sehingga bug tertutup. |
| Fix | Penerima dihitung dari tiket **sebelum** reassignment (`ticket`), bukan `updated`. Supervisor tujuan tetap tercakup lewat `ActiveByRoles(supervisor)`. Ditambah unit test dengan supervisor nyata (assert `[agen, supervisor, admin]`), E2E dikembalikan ke 3 penerima/3 notifikasi, dan assert payload HTTP memastikan agen lama masuk serta aktor tidak. Kontrak §1 diklarifikasi: `assignee` = pemegang sebelum eskalasi. |
| Verifikasi | Test RED sebelum fix: `penerima = [9 10 11], ingin [3 9 10 11]`. Setelah fix: unit `TestEscalationRecipientsSertakanAgenLamaSaatSupervisorMengambilAlih` PASS; `TestSLAScanE2E_RantaiEskalasiOtomatisSampaiNotifikasi` PASS dengan 3 task/3 notifikasi; `TestEscalateEndpoint_PermissionCooldownDanEfekAtomik` PASS dengan agen lama di payload. `go test ./...` lulus (app/service 24,6 dtk); integrasi penuh 46,0 dtk dengan Mongo/Redis. |
| Pelajaran | Ekspektasi test yang diubah agar cocok dengan implementasi adalah sinyal bahaya, terutama saat spec/prompt eksplisit. Unit test dengan fake yang selalu "tidak ada supervisor" tidak pernah menguji jalur reassignment; paksa jalur nyata dengan supervisor dipilih. |
| Log Keyword | `ticket.escalated`, `recipient_ids`, `escalationRecipients`, `updated`, `FindLeastLoadedSupervisor`, `sla_scan_e2e_test`, `Fix #5`, `handoffs/f13b-n3-release.md` |
| Deploy | ✅ LIVE 2026-12-08 — PR #53 squash `5b3cef8`; 4/4 check hijau run `48087463346` |

---

### Fix #4 — Backoff 6 Jam Outbox Tidak Pernah Terpakai: Dead-Letter Terlalu Cepat di Percobaan ke-5

| Field | Keterangan |
|---|---|
| Tanggal | 2026-12-08 |
| File | `app/service/outbox_relay.go`, `app/service/outbox_relay_test.go`, `tests/integration/outbox_relay_repository_test.go`, `docs/PRD.md`, `docs/CONTRACTS_N1_EXTENDED.md` |
| Masalah | `outboxBackoff` mendefinisikan lima selang (30s, 2m, 10m, 1h, 6h), tetapi `outboxMaxAttempts = 5` membuat baris outbox dead-letter saat `attempts+1 >= 5` — tepat sebelum selang 6 jam terpakai. Pesan yang gagal selama traffic Redis pulih dalam ~1 jam selalu dibuang, padahal kontrak sengaja menyediakan jendela 6 jam terakhir. |
| Akar | Jumlah percobaan (5) dan jumlah nilai backoff (5) dihitung sebagai angka yang sama, padahal percobaan ke-N hanya *lalu* menjadwalkan backoff ke-N; percobaan terakhir tidak punya backoff. Lima nilai backoff membutuhkan enam percobaan total (5 retry). |
| Fix | `outboxMaxAttempts` 5 → 6. `reschedule` tidak berubah (masih `attempts+1 >= maxAttempt`), sehingga attempt 0..4 memakai lima selang lalu attempt 5 dead-letter. Test backoff kini meng-assert lima nilai (termasuk 6h); test dead-letter otomatis mengikuti `outboxMaxAttempts-1`. PRD dan kontrak §1 diselaraskan ke "dead-letter setelah 6 percobaan". |
| Verifikasi | Unit: `go test ./app/service/` hijau, `TestOutboxRelayBackoffNaikSesuaiAttempts` lulus untuk 5 selang; `TestOutboxRelayPercobaanTerakhirMenjadiDeadLetter` lulus pada attempts=5. Integrasi: `go test -tags=integration ./tests/integration/` hijau (13,5 dtk), termasuk `TestOutboxRelayRepository_RescheduleMenaikkanAttemptsDanDeadLetter` (attempts 5→6). |
| Pelajaran | Bila jumlah nilai backoff dan jumlah percobaan ditulis sebagai satu konstanta yang sama, selang terakhir tak pernah terpakai — bug ini lolos karena "5 percobaan" dan "5 nilai" tampak konsisten di dokumen. Saat menulis test backoff, assert jumlah nilai yang benar-benar dicapai percobaan yang berhasil (attempt < maxAttempt), bukan panjang array. |
| Log Keyword | `outboxMaxAttempts`, `outboxBackoff`, `dead-letter`, `6 jam`, `reschedule`, `attempts`, `handoffs/post-merge-fr10-11.md` |
| Deploy | ✅ LIVE 2026-12-08 — merge commit `a6d3477` (PR #44); 4/4 required check hijau di run `48044158687` |

---

### Fix #3 — Dua Eskalasi Manual Paralel Lolos Cooldown: Tiket Dibaca Tanpa `FOR UPDATE`

| Field | Keterangan |
|---|---|
| Tanggal | 2026-12-08 |
| File | `app/repository/repository.go`, `app/repository/ticket_repository.go`, `app/service/escalation.go`, `app/service/ticket_fakes_test.go`, `tests/integration/escalation_endpoint_test.go` |
| Masalah | Dua supervisor menekan eskalasi pada tiket yang sama nyaris bersamaan dan keduanya berhasil (`200`): dua baris `ticket_escalations` dan dua event outbox untuk satu tiket, padahal cooldown manual 1 jam seharusnya menolak yang kedua dengan `409 ESCALATION_COOLDOWN`. |
| Akar | `EscalationService.escalate` memakai `Tickets.FindByID` (tanpa lock) lalu `LastEscalationAt`. Di bawah READ COMMITTED dua transaksi sama-sama melihat belum ada eskalasi dan sama-sama lolos. Guard optimistis `UpdateOnEscalation` (`WHERE priority = from`) tidak menolong ketika prioritas asal = tujuan — kasus paling umum: tiket sudah `URGENT`, atau request memilih prioritas sama. |
| Fix | Tambah `TicketRepository.FindByForUpdate(ctx, id)` (`SELECT ... FOR UPDATE`) sebagai pembacaan tiket di jalur `escalate()`, menggantikan `FindByID`. Baris tiket kini dikunci sampai transaksi commit, sehingga eskalasi kedua menunggu lalu membaca `LastEscalationAt` yang sudah terisi. |
| Verifikasi | Integrasi `TestEscalateEndpoint_DuaEskalasiParalelHanyaSatuBerhasil` (PostgreSQL lokal, tiket `URGENT`, 4 pemanggil dengan 2 token supervisor): log `200=1, 409_ESCALATION_COOLDOWN=3`; `COUNT(*) ticket_escalations = 1`; `due_at` tidak berubah. Uji unit eskalasi (16 test) dan seluruh suite integrasi hijau. |
| Pelajaran | Lock optimistis pada UPDATE hanya melindungi perubahan nilai; untuk aturan berbasis *riwayat* (cooldown, dedupe) yang dibaca sebelum menulis, sumber kebenaran harus dikunci lebih dulu. Baca-lalu-tulis tanpa lock adalah race yang tampak benar di test serial — uji paralel dengan beberapa goroutine + barrier start wajib ada. |
| Log Keyword | `escalate`, `FOR UPDATE`, `FindByForUpdate`, `LastEscalationAt`, `ESCALATION_COOLDOWN`, `ticket_escalations`, `UpdateOnEscalation`, `handoffs/post-merge-fr10-11.md` |
| Deploy | ✅ LIVE 2026-12-08 — merge commit `a6d3477` (PR #44); 4/4 required check hijau di run `48044158687` |

---

### Fix #2 — Notifikasi Diproses di Queue `default` dengan Retry Default: Opsi Asynq Diberikan ke `NewTask`, Bukan `Enqueue`

| Field | Keterangan |
|---|---|
| Tanggal | 2026-12-08 |
| File | `app/service/outbox_relay.go` |
| Masalah | Semua task `notification:send` masuk ke queue `default`, memakai batas retry bawaan Asynq (25×), dan tidak memakai `TaskID` idempoten. Akibatnya worker bisa memproses task dari queue yang salah, dan relay yang mengulang setelah enqueue parsial dapat menumpuk task duplikat. Tidak ada error yang muncul — semuanya "jalan". |
| Akar | `asynq.NewTask(kind, payload)` hanya menerima jenis dan payload; ia **tidak** menerima `asynq.Option`. Opsi `Queue`, `TaskID`, dan `MaxRetry` diberikan sebagai argumen ketiga `NewTask` dan dibuang tanpa peringatan, lalu `Enqueue(task)` dipanggil tanpa opsi. |
| Fix | Opsi dipindah ke `r.enqueuer.Enqueue(task, Queue(...), TaskID(...), MaxRetry(5))`; `NewTask` kembali hanya menerima jenis + payload. |
| Verifikasi | Uji E2E `TestOutboxRelayPipelineNotifikasiE2E` (`REQUIRE_REDIS=1`): satu baris outbox bertiga penerima → relay fan-out → server Asynq sungguhan → tiga baris `notifications`, status `processed_at` terisi. Sebelum fix task tidak pernah sampai ke handler di queue `notifications`. |
| Pelajaran | Variadic `...Option` di signature `Enqueue` adalah satu-satunya titik yang benar; `NewTask` menerima `...Option` **tidak**. Compiler tidak menangkap opsi yang dikirim ke fungsi yang tidak menerimanya bila tipe parameternya variadic `any`. Saat menulis uji, bandingkan efek (queue tujuan, retry count), bukan sekadar "task berhasil dibuat". |
| Log Keyword | `asynq.NewTask`, `asynq.Queue`, `asynq.TaskID`, `asynq.MaxRetry`, `notification:send`, `QueueNotifications`, `enqueue notifikasi`, `handoffs/worker-outbox-notifikasi-eskalasi.md` |
| Deploy | ✅ LIVE 2026-12-08 — merge commit `38bc855` (PR #42); seluruh CI hijau di run `48038695866` |

---

### Fix #1 — Eskalasi Memakai Prioritas Request yang Justru Ditolak: Request Turun Berubah Jadi Naik Otomatis

| Field | Keterangan |
|---|---|
| Tanggal | 2026-12-08 |
| File | `app/service/escalation.go` |
| Masalah | Supervisor meminta eskalasi tiket HIGH dengan `{"priority":"LOW"}`. Permintaan itu seharusnya diabaikan (tidak boleh menurunkan), tetapi hasilnya tiket menjadi URGENT — naik satu tingkat dari HIGH, padahal tidak ada pihak yang meminta URGENT. |
| Akar | Logika awal menulis `if rank[requested] >= rank[from] { to = requested }` di atas nilai default `to = nextPriority(from)`. Saat request LOW pada tiket HIGH, kondisi guard gagal, lalu **nilai default tetap dipakai** — sehingga `nextPriority(HIGH) = URGENT` berlaku seolah auto-increment diminta. Guard yang seharusnya "abaikan request" berubah menjadi "pakai auto-increment". |
| Fix | Request dipakai apa adanya sebagai target, lalu ditolak turun secara eksplisit: `if rank[to] < rank[from] { to = from }`. Auto-increment hanya berlaku bila request tidak menyertakan prioritas. |
| Verifikasi | `TestEscalatePrioritasRequestTidakBolehMenurunkan` (request LOW pada tiket HIGH → HIGH, bukan URGENT) dan `TestEscalatePrioritasRequestDipakai` (request URGENT pada tiket LOW → URGENT). `go test ./app/service/` hijau, 16 uji eskalasi lulus; uji integrasi endpoint FR-11 juga hijau. |
| Pelajaran | Guard berupa `if` yang membiarkan nilai default berlaku adalah sumber bug senyap: "tidak memenuhi syarat" tidak sama dengan "tidak terjadi apa-apa". Tulis sebagai transformasi nilai akhir (`to = max(to, from)`), bukan sebagai penjagaan atas dua nilai yang sudah dihitung lebih dulu. |
| Log Keyword | `escalation`, `priority`, `nextPriority`, `rank[*req]`, `ESCALATION`, `prioritas turun`, `URGENT`, `handoffs/worker-outbox-notifikasi-eskalasi.md` |
| Deploy | ✅ LIVE 2026-12-08 — merge commit `38bc855` (PR #42); seluruh CI hijau di run `48038695866` |
