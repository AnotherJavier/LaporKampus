# CHANGELOG_FIXES — lapor-kampus

Riwayat perbaikan bug yang SUDAH TERVERIFIKASI (terbaru → terlama).
Pekerjaan yang masih berjalan ada di `handoffs/`; pengetahuan selesai ada di `docs/`.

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
