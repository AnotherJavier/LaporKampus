# Demo N3 — FR-10, FR-11, FR-13

Skrip [`scripts/demo.sh`](../scripts/demo.sh) mendemontrasikan alur ujung-ke-ujung
LaporKampus memakai HTTP API sungguhan, bukan data palsu. Skrip hanya menambah
data demo dan tidak menghapus apa pun.

## Prasyarat

1. Infrastruktur hidup: `make up` (Postgres, Mongo, Redis).
2. Migrasi sudah diterapkan: `make migrate-up`.
3. Server + worker berjalan: `make run` (role `all`).
4. Admin awal sudah di-seed:

   ```bash
   SEED_ADMIN_USERNAME=admin \
   SEED_ADMIN_EMAIL=admin@kampus.ac.id \
   SEED_ADMIN_PASSWORD=Admin12345 \
   make seed
   ```

5. `curl` dan `jq` terpasang.

## Menjalankan

```bash
make demo
# atau
BASE_URL=http://localhost:3000/api/v1 bash scripts/demo.sh
```

Nilai yang dapat diubah lewat environment:

| Variabel | Bawaan | Keterangan |
|---|---|---|
| `BASE_URL` | `http://localhost:3000/api/v1` | Alamat API |
| `DEMO_ADMIN_USERNAME` / `DEMO_ADMIN_PASSWORD` | `admin` / `Admin12345` | Akun admin seed |
| `DEMO_PASSWORD` | `Rahasia123` | Kata sandi akun demo yang dibuat |
| `DEMO_SUFFIX` | timestamp | Sufiks unik agar aman dijalankan berulang |
| `DEMO_RATELIMIT` | `1` | `0` untuk melewati langkah rate limit |

## Yang diverifikasi

| Langkah | Bukti |
|---|---|
| 1 | `/health` dan `/readyz` menjawab 200 |
| 2–3 | Admin membuat agen, supervisor; mahasiswa registrasi; kategori SLA 24 jam |
| 4 | Tiket baru menulis outbox → relay → Asynq → notifikasi supervisor |
| 5 | Supervisor menugaskan tiket; agen menerima notifikasi penugasan |
| 6 | Pesan agen tersimpan di Mongo dan terbaca oleh pemohon |
| 7 | Siklus `OPEN → ASSIGNED → IN_PROGRESS → WAITING_USER → IN_PROGRESS → RESOLVED` |
| 8 | CSAT 201; pengiriman kedua ditolak `409 CSAT_ALREADY_SUBMITTED` |
| 9 | Eskalasi manual menaikkan prioritas ke `HIGH` tanpa mengubah `due_at`; eskalasi kedua `409 ESCALATION_COOLDOWN` |
| 10 | Dasbor menghitung tiket selesai, on-time, dan rata-rata CSAT |
| 11 | Notifikasi agen dapat ditandai dibaca dan unread berkurang satu |
| 12 | Login berlebih dijawab `429` dengan `Retry-After` dan `X-RateLimit-*` |

Contoh keluaran akhir:

```
== Selesai ==
Semua langkah demo N3 berhasil.
Tiket utama : TKT-00000001 (id=1)
Akun demo   : demo.mhs.<sufiks> / demo.agen.<sufiks> / demo.sup.<sufiks>
Kata sandi  : Rahasia123
```

## Catatan

- Notifikasi bersifat asinkron. Skrip menunggu maksimal 25 detik; bila habis,
  pastikan worker berjalan (`make run`, bukan `make run-api`).
- Langkah rate limit ikut menembak limit login per IP. Setelah demo, login dari
  IP yang sama dapat tertahan hingga jendela satu menit berakhir. Jalankan
  `DEMO_RATELIMIT=0 make demo` untuk melewatinya.
- Eskalasi otomatis (`sla:scan`) berjalan tiap menit di worker, tetapi demo
  memakai eskalasi manual karena tiket baru memiliki `due_at` 24 jam ke depan.
- Uji matriks peran empat peran tersedia terpisah:

  ```bash
  DB_NAME=lapor_kampus_test go test -tags=integration \
    ./tests/integration -run TestN3RoleMatrix -v
  ```
