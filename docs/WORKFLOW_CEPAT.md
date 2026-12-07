# Workflow Cepat — LaporKampus

Mode kerja untuk mengejar deadline. Dokumen ini **menggantikan aturan
pembagian kerja di [`WORKFLOW.md`](WORKFLOW.md) §4–§6** dan, selama mode cepat,
menggantikan tabel **Kepemilikan file** serta aturan merge di
[`PRD.md`](PRD.md) §10. Yang **tidak** berubah: aturan arsitektur di PRD §4,
aturan infrastruktur (Docker, `.env`, troubleshooting), dan `main` yang tetap
dilindungi CI.

Tujuan: tiga orang bekerja **benar-benar paralel** tanpa saling menunggu,
sementara jejak PR dan CI tetap ada untuk laporan.

---

## 1. Inti perubahan

| Aspek | `WORKFLOW.md` (lama) | `WORKFLOW_CEPAT.md` (baru) |
|---|---|---|
| Pembagian kerja | Per layer: model / repository / service / route | Per **fitur end-to-end** (vertical slice) |
| Urutan merge | `model → repository → service → route` | Kontrak dulu, lalu semua fitur paralel |
| Satu fitur = | 3 PR milik 3 orang, berurutan | 1 PR milik 1 orang, plus PR kontrak/shell bila perlu |
| Review | Review tidak wajib | Review/approval tidak wajib; **CI hijau** |
| Branch | Satu branch personal tetap | Branch per fitur, umur < 3 hari |
| Merge | `--merge`, squash dilarang | `--squash` untuk feature branch |
| WIP | Tidak diatur | WIP tidak dibatasi |

Yang **tidak** berubah: PRD tetap sumber kebenaran, `main` tetap dilindungi,
CI wajib hijau, dan dilarang `push --force` ke branch bersama.

---

## 2. Kepemilikan per fitur

Satu orang memiliki satu fitur dari `repository` sampai `route`; `app/model`
sudah dibekukan di F0. Batas bukan lagi direktori, melainkan **file**.

| Domain / fitur | Pemilik | File utama |
|---|---|---|
| Tiket inti: create, list, detail, SLA, outbox | Javier | `app/repository/ticket_query.go`, `app/repository/ticket_repository.go`, `app/repository/ticket_event_repository.go`, `app/repository/ticket_outbox_repository.go`, `app/service/ticket_query.go`, `route/ticket.go` |
| Assign + kuota agen + konkurensi | Pablo | `app/repository/ticket_assign.go`, `app/service/ticket_assign.go`, `tests/integration/ticket_assign_test.go`, `tools/loadtest/` |
| Mesin status + audit | Irshad | `app/service/ticket_status.go`, `app/repository/ticket_status.go`, `tests/integration/ticket_status_test.go` |
| Kategori + kebijakan SLA | pemilik bebas | `app/repository/category_repository.go`, `app/service/category.go` |
| Utas pesan (Mongo) | Javier | `app/repository/message_repository.go`, `app/service/message.go` |
| CSAT (Mongo) | pemilik bebas | `app/repository/csat_repository.go`, `app/service/csat.go` |
| Outbox relay + worker notifikasi | Irshad | `app/service/outbox.go`, `worker.go`, `app/repository/outbox_repository.go` |
| Eskalasi SLA | Irshad | `app/service/escalation.go` |
| Dasbor & laporan | Pablo | `app/repository/dashboard_repository.go`, `app/service/dashboard.go`, `route/dashboard.go` |
| Wiring, migrasi, CI, docs | Irshad (integrator) | `main.go`, `route/route.go`, `migrations/`, `.github/`, `go.mod` |

`app/service/doc.go` dan `app/repository/repository.go` adalah **kontrak**,
bukan area bebas. Menambah interface di sana = PR kontrak tersendiri.

### File bersama

| File / direktori | Aturan |
|---|---|
| `app/model/` | Beku. Perubahan lewat PR `fix(model): ...` kecil, tidak dicampur PR fitur. |
| `app/service/ticket.go` | Shell `Ticket`: struct, daftar dependensi, dan `NewTicket`. Dibekukan di F1c; setelah merged, method baru masuk file fitur masing-masing. |
| `app/repository/ticket_repository.go` | Helper pemindaian baris tiket (`scanTicket`, daftar kolom SELECT). Diisi pemilik F2 di PR pertama, setelah itu hanya dipakai fitur lain. |
| `route/route.go` | Hanya integrator. Penambahan field `Dependencies` biasanya 1 baris per fitur. |
| `route/<domain>.go` | Pemilik domain. Interface handler di file ini adalah kontrak ke `app/service`. |
| `main.go` | Hanya integrator. |
| `migrations/` | **Satu PR migrasi terbuka pada satu waktu.** `make migrate-create` memakai `-seq`, jadi dua orang yang membuat migrasi bersamaan akan bentrok nomor. |
| `go.mod`, `go.sum`, `Makefile`, `.github/` | Integrator, lewat PR terpisah. |
| `.env`, `docker-compose.override.yml` | Lokal, tidak di-commit. |

---

## 3. Kontrak dulu (0,5–1 hari per milestone)

Sebelum fitur dikerjakan paralel, bekukan kontraknya dalam satu PR kecil:

1. Struct request/response dan tipe di `app/model/`.
2. Interface handler di `route/<domain>.go` (sudah ada untuk `auth`, `category`, `ticket`).
3. Interface repository di `app/repository/repository.go`.
4. Signature service dan daftar method-nya.
5. File migrasi bila fitur butuh tabel baru.

Setelah PR kontrak merged, semua orang boleh mulai menggunakan
stub/mock tanpa menunggu implementasi siapa pun.

Contoh:

```bash
git switch -c feat/javier/ticket-contract origin/main
# sunting route/ticket.go, app/repository/repository.go, app/model/
make fmt && make lint && make test
git push -u origin HEAD
gh pr create --base main --draft --title "feat(ticket): kontrak handler dan repository"
gh pr ready <nomor>
```

**Aturan keras:** kontrak yang sudah merged tidak diubah di tengah fitur.
Kalau ternyata kurang, buka PR kontrak baru dan kabari tim — jangan
diselipkan ke PR fitur.

---

## 4. Ritme harian

| Waktu | Kegiatan | Durasi |
|---|---|---|
| Pagi | Sinkron 10 menit: apa yang merged, siapa mengerjakan apa, siapa terblokir | 10 menit |
| Pagi | `git fetch origin --prune && git rebase origin/main`, nyalakan infra | 10 menit |
| Siang | PR pertama dibuka (draft boleh); CI dijalankan | — |
| Sore | Merge window: PR hijau di-merge | 30 menit |
| Malam | Post-merge verification bila ada PR yang belum terverifikasi | 10 menit |

Aturan tambahan:

- WIP tidak dibatasi; pakai branch + checkout terpisah per feature.
- **Blokir > 2 jam → pairing**, jangan didiamkan. Berdua di satu layar lebih
  cepat daripada dua orang buntu.
- **Feature branch umur maksimal 3 hari.** Lebih dari itu, pecah jadi dua PR
  atau merge sebagian di belakang kontrak yang sudah ada.

---

## 5. Alur satu fitur

```bash
# 1. mulai dari main terbaru
git fetch origin --prune
git switch -c feat/pablo/ticket-assign origin/main

# 2. implementasi end-to-end: repo → service → route (file sendiri)
make fmt && make lint && make test
make test-integration        # bila menyentuh database

# 3. push dan buka PR
git push -u origin HEAD
gh pr create --base main --draft \
  --title "feat(ticket): assign dengan kuota agen" \
  --body "Apa, mengapa, cara menguji"
gh pr ready <nomor>

# 4. setelah CI hijau
git fetch origin && git rebase origin/main
git push --force-with-lease    # hanya ke branch fitur sendiri
gh pr merge <nomor> --squash --delete-branch
```

Wiring ke `main.go` dan `route/route.go` **tidak** dilakukan pemilik fitur;
integrator mengerjakan perakitan satu kali per milestone. Kalau field
`Dependencies` memang perlu ditambah sebelum milestone selesai, minta integrator
lewat PR satu baris — jangan diselipkan ke PR fitur.

Bila perlu mengerjakan dua hal sekaligus di satu laptop, pakai worktree:

```bash
git worktree add ../lk-pablo-assign feat/pablo/ticket-assign
```

---

## 6. Merge cepat

**Syarat merge:** CI hijau; rebase `origin/main`; test lokal relevan hijau;
scope hanya file milik fitur; no secrets; no unapproved scope; no conflict;
no pending required check.

Checklist penulis PR:

- [ ] Perilaku sesuai FR yang dituju, tidak ada endpoint di luar PRD.
- [ ] Error lewat `helper.AppError`, respons lewat `helper.Success*`.
- [ ] Query memakai `helper.RequestContext(c)`; operasi multi-tabel lewat `TxManager`.
- [ ] Ada unit test untuk aturan bisnis baru.
- [ ] Hanya file milik fitur ini yang berubah.
- [ ] `make fmt`, `make lint`, `make test`; `make test-integration` bila menyentuh repository + test DB.
- [ ] Conventional Commits; PR description apa + mengapa + cara test + hasil verifikasi.

**Review/approval tidak wajib.** Merge sendiri dengan `--squash`.
Post-merge verification bisa dijalankan, tetapi tidak menunggu reviewer.
Aturan ini menjaga kecepatan tanpa menghapus bukti proses untuk laporan.

---

## 7. Integrasi per milestone

Integrator (Irshad) mengerjakan satu PR integrasi di akhir setiap milestone:

| Isi PR integrasi | Contoh |
|---|---|
| Field baru di `Dependencies` | `Ticket route.TicketHandler` |
| Perakitan di `main.go` | `ticketSvc := service.NewTicket(...)` |
| Route baru | `registerTickets(api, deps)` |
| Integration test lintas fitur | create → assign → resolve |

Ukurannya kecil (biasanya < 60 baris) sehingga cepat di-review. Kalau PR
integrasi sampai besar, berarti kontrak di awal milestone kurang lengkap.

---

## 8. Migrasi database

- Migrasi dibuat **satu per satu**; cek grup sebelum menjalankan
  `make migrate-create NAME=...`.
- Nomor yang sedang dipakai: `000001_init`, `000002_ticket_events`.
- Satu PR migrasi + kode yang memakainya boleh digabung **hanya** bila
  pemiliknya orang yang sama.
- Migrasi yang sudah merged ke `main` tidak boleh diubah; perbaikan = migrasi baru.

**Catatan CI:** job `integration` di `.github/workflows/ci.yml` hanya
menyediakan service **Postgres**. Uji integrasi yang membutuhkan Mongo atau
Redis (M3) belum berjalan di CI, jadi untuk sementara verifikasi dilakukan
lokal dengan `make up && make test-integration`. Menambah service Mongo/Redis
ke job itu adalah tugas integrator, dan sebaiknya dikerjakan di awal M3.

---

## 9. Pembagian sisa pekerjaan

### M2 — Domain tiket

| # | Fitur | Pemilik | Bergantung pada | Selesai bila |
|---|---|---|---|---|
| F0 | Model `ticket`/`ticket_event`, migrasi `000002`, config kuota | Irshad | — | **merged** (#28, #29) |
| F1a | Kontrak route + RBAC tiket dan kategori | Javier | F0 | **merged** (#27) |
| F1b | Kontrak repository kategori dan tiket | Pablo | F0 | **merged** (#30) |
| F1c | Shell `service.Ticket`: struct, dependensi, `NewTicket`, tanpa method | Javier | F1a, F1b | merged di hari yang sama |
| F2 | Create/list/detail + `due_at` dari SLA + outbox dalam satu transaksi | Javier | F1c | Endpoint hidup, unit + integration test hijau |
| F3 | Assign + kuota agen + uji konkurensi | Pablo | F1c | `go test -race` membuktikan kuota tidak terlampaui |
| F4 | Mesin status murni + audit `ticket_events` | Irshad | F1c | Transisi ilegal → `INVALID_TRANSITION`, tercatat |
| F5 | Kategori + kebijakan SLA (CRUD) | pemilik bebas | F1a, F1b | Admin bisa mengelola kategori |
| F6 | Wiring tiket + kategori ke `main.go` | Irshad | F2–F5 | `make run` menyajikan seluruh endpoint tiket |

F2–F5 berjalan bersamaan karena masing-masing menambah **file sendiri**. Satu-
satunya file yang disentuh lebih dari satu orang adalah `app/service/ticket.go`
(shell F1c) dan `app/repository/ticket_repository.go` (helper scan F2); keduanya
dibekukan setelah PR pertamanya merged, sehingga tidak ada tabrakan berikutnya.

Kalau F1c belum ada, F3 dan F4 akan membuat struct `Ticket` sendiri-sendiri dan
bertabrakan. Jangan mulai F3/F4 sebelum F1c merged.

### M3 — MongoDB + async

| # | Fitur | Pemilik | Bergantung pada |
|---|---|---|---|
| F7 | Utas pesan (`ticket_messages`) | Javier | M2 merged |
| F8 | CSAT (`csat_reviews`, unique index) | pemilik bebas | M2 merged |
| F9 | Outbox relay + worker notifikasi | Irshad | M2 merged |
| F10 | Notifikasi tersimpan (migrasi `000003`) | Irshad | F9 |

### M4 — SLA + laporan

| # | Fitur | Pemilik | Bergantung pada |
|---|---|---|---|
| F11 | Eskalasi otomatis lewat worker | Irshad | F9 |
| F12 | Dasbor ringkasan + beban agen | Pablo | M2 merged |
| F13 | Pengerasan: rate limit, coverage ≥ 90%, skrip demo | pemilik bebas | F7–F12 |

Kalau satu orang selesai lebih awal, ambil item **pemilik bebas** yang belum
dikerjakan. Jangan mengambil item milik orang lain tanpa menukar secara eksplisit
di grup.

---

## 10. Branch, commit, PR

| Jenis | Pola nama | Contoh |
|---|---|---|
| Fitur | `feat/<nama>/<fitur>` | `feat/pablo/ticket-assign` |
| Perbaikan | `fix/<nama>/<masalah>` | `fix/javier/due-at-utc` |
| Tes | `test/<nama>/<cakupan>` | `test/irshad/ticket-status` |
| Dokumen | `docs/<nama>/<topik>` | `docs/irshad/adr-outbox` |

- Branch personal (`irsad`, `javier`, `pablo`) hanya untuk eksperimen lokal
  atau backup, **bukan** untuk PR.
- Commit memakai Conventional Commits; satu commit satu maksud.
- Ukuran PR: satu fitur, idealnya < 400 baris diff. Lebih dari itu, pecah
  menjadi "kontrak" + "implementasi".
- Squash merge untuk feature branch; branch boleh dihapus setelah merge.
- Jangan `--force` ke `main` atau branch orang lain. `--force-with-lease`
  hanya untuk branch fitur sendiri setelah rebase.

---

## 11. Definition of Done (versi cepat)

- [ ] Perilaku sesuai FR, tanpa endpoint di luar PRD.
- [ ] Unit test untuk aturan baru; `make test-race` hijau.
- [ ] `make fmt`, `make lint`, `make test` hijau.
- [ ] `make test-integration` hijau bila menyentuh repository.
- [ ] Hanya file milik fitur ini yang berubah.
- [ ] PR description: apa, mengapa, cara menguji.
- [ ] Sudah rebase ke `origin/main` terbaru.

---

## 12. Yang dilarang

1. Mengerjakan fitur orang lain tanpa penukaran tugas yang eksplisit.
2. Menyentuh `main.go`, `route/route.go`, atau `migrations/` di PR fitur
   tanpa koordinasi integrator.
3. Menambah layer, endpoint, tabel, atau dependensi baru di luar PRD.
4. Mengubah migrasi yang sudah ada di `main`.
5. Menyimpan kredensial atau `.env` di commit.

---

## 13. Target waktu

Dengan tiga orang bekerja paralel dan kontrak dibekukan di hari pertama:

| Hari | Fokus | Hasil |
|---|---|---|
| 1 | Kontrak M2 + sinkronisasi branch | Semua orang bisa mulai |
| 2–4 | F2, F3, F4, F5 paralel | Domain tiket selesai |
| 5 | F6 integrasi + integration test | `make run` menyajikan endpoint tiket |
| 6–8 | F7, F8, F9, F10 paralel | Utas, CSAT, notifikasi |
| 9 | F11, F12 paralel | Eskalasi + dasbor |
| 10 | F13 pengerasan, laporan, demo | Siap dinilai |

Target ini realistis bila kontrak di-freeze, CI hijau, konflik shared-file
ditangani integrator, PR < 400 baris, dan pekerjaan independent dijalankan
paralel. Kalau satu PR tertahan lebih dari 1 hari, itu sinyal untuk memecah
PR atau pairing — bukan menambah jam kerja.

---

## 14. Setelah deadline

Sebelum demo dan pengumpulan laporan, kembali ke aturan [`WORKFLOW.md`](WORKFLOW.md):

- Bekukan fitur (feature freeze) minimal 1 hari sebelum demo.
- Jalankan checklist lengkap `WORKFLOW.md` §10 di `main`.
- Pastikan setiap anggota punya PR yang merged sebagai bukti kontribusi.
- Perbarui `PRD.md` bila ada keputusan yang menyimpang dari baseline.
