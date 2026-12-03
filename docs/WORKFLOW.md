# Workflow Tim — LaporKampus

Panduan operasional harian untuk anggota tim. Dokumen ini melengkapi
[`PRD.md`](PRD.md) dan [`ARCHITECTURE.md`](ARCHITECTURE.md).

---

## 1. Setup pertama (sekali per orang)

```bash
git clone https://github.com/AnotherJavier/LaporKampus.git
cd LaporKampus

cp .env.example .env
openssl rand -hex 32        # tempel hasilnya ke JWT_SECRET=

# biarkan DB_* apa adanya; jangan diisi kredensial Postgres lokal
make up
make migrate-up
```

Pastikan akun GitHub sendiri yang aktif:

```bash
gh auth status
```

Kalau `gh auth status` menampilkan akun orang lain, PR akan tercatat atas nama
akun tersebut.

---

## 2. Tiga lapis Docker

| Lapis | Arti | Hilang bila |
|---|---|---|
| Image | hasil build kode (`lapor-kampus-api`) | dihapus atau di-build ulang |
| Container | proses yang berjalan | `docker compose down` |
| Volume | data Postgres/Mongo/Redis | `docker compose down -v` |

Konsekuensi:

- Mematikan laptop **tidak** menghapus data.
- Image hanya berubah saat di-build, bukan saat dipakai.
- `make up` dan `make down` **tidak** menghapus data.

---

## 3. Ritual harian

### Membuka proyek

```bash
git switch <branch-anda>
git fetch origin
git merge origin/main        # di main cukup: git pull --ff-only

docker compose ps            # cek container
make up                      # nyalakan infra (aman diulang)
docker compose ps            # tunggu status healthy

make migrate-up              # hanya bila ada migrasi baru

make run                     # mode host
# atau
make app-up                  # mode container (rebuild image)
```

### Menutup proyek

```bash
docker compose stop          # akhir hari; data aman
# atau
make down                    # akhir minggu; container dihapus, data aman
```

**Jangan** menjalankan `docker compose down -v` kecuali memang ingin
menghapus seluruh data. Untuk reset yang disengaja:

```bash
make reset-db CONFIRM=1
```

### Setelah laptop menyala ulang

```bash
docker compose ps
make up
docker compose ps
```

Infrastruktur tidak otomatis menyala setelah reboot; `make up` wajib dijalankan.

---

## 4. Branch personal

Setiap anggota memakai satu branch tetap:

| Anggota | Branch |
|---|---|
| Irsad | `irsad` |
| Javier | `javier` |
| Pablo | `pablo` |

Branch dibuat dari `main` dan **tidak dihapus** setelah PR merged.

```bash
# sinkronkan sebelum mulai
git switch pablo
git fetch origin
git merge origin/main

# commit dan push
git push
```

Commit hanya di direktori milik sendiri:

| Pemilik | Direktori |
|---|---|
| Irshad | `app/model/`, `config/`, `database/`, `migrations/`, `docs/`, `.github/`, file root |
| Javier | `app/service/`, `helper/`, `middleware/`, `route/` |
| Pablo | `app/repository/`, `tests/integration/`, `tools/` |

---

## 5. `fetch --prune` tidak memindahkan atau memperbarui branch

Ini sumber kesalahpahaman yang paling sering terjadi:

| Perintah | Yang benar-benar terjadi |
|---|---|
| `git fetch --prune` | mengunduh commit baru dan menghapus `origin/*` yang sudah tidak ada. Branch kerja **tidak berubah** |
| `git pull --ff-only` | memperbarui branch yang **sedang aktif**, bukan `main` |
| `git merge origin/main` | memasukkan perubahan `main` ke branch yang sedang aktif |

Jadi setelah PR orang lain merged, langkahnya:

```bash
git fetch origin --prune
git switch main
git pull --ff-only          # main lokal diperbarui
git switch pablo
git merge origin/main       # branch pablo diperbarui
git push
```

`git fetch` saja **tidak** membuat branch teman Anda berisi kode terbaru.

---

## 6. Commit dan pull request

Format commit:

```
feat(auth): tambah use case login
fix(ticket): tolak transisi status ilegal
test(repo): tambah kasus kuota agen
docs(workflow): perjelas ritual docker
```

Ukuran PR: satu unit kerja, idealnya di bawah 400 baris diff.

```bash
git add app/repository tests/integration tools
git commit -m "feat(repo): tambah kontrak ticket repository"
git push

gh pr create --base main --head pablo --draft \
  --title "feat(repo): ticket repository" \
  --body "Apa, mengapa, dan cara menguji"
gh pr ready <nomor>
```

Aturan:

- Review dilakukan anggota lain, bukan penulis PR.
- Minimal 1 approval dan CI hijau.
- Merge memakai `--merge`, bukan squash.
- Jangan `git push --force` setelah PR dibuka.
- Jangan `--delete-branch` untuk branch personal.

```bash
gh pr merge <nomor> --merge
```

---

## 7. `.env` per laptop

`.env` tidak di-commit. Setiap orang membuat sendiri dari `.env.example`.

| Nilai | Aturan |
|---|---|
| `DB_USER`, `DB_PASSWORD`, `DB_NAME` | ikuti template (`lapor` / `lapor` / `lapor_kampus`) |
| `DB_PORT` | `5433` (port host container) |
| `MONGO_PORT`, `REDIS_PORT` | hanya diubah bila port host bentrok |
| `DATABASE_URL` | **biarkan kosong**; bila diisi, ia menimpa `DB_*` |
| `JWT_SECRET` | wajib unik per orang |
| `APP_PORT` | `3000` |

`DB_USER`, `DB_PASSWORD`, dan `DB_NAME` adalah kredensial **PostgreSQL di
Docker**, bukan PostgreSQL lokal. Nilainya hanya dipakai saat volume pertama
kali dibuat; setelah itu mengubah `.env` tidak mengubah isi database.

Kalau port host bentrok, jangan edit `docker-compose.yml`. Buat
`docker-compose.override.yml` (sudah di-`.gitignore`):

```yaml
services:
  postgres:
    ports: ["5434:5432"]
  mongo:
    ports: ["27019:27017"]
  redis:
    ports: ["6381:6379"]
```

lalu sesuaikan `.env`: `DB_PORT=5434`, `MONGO_PORT=27019`,
`MONGO_URI=mongodb://localhost:27019`, `REDIS_PORT=6381`,
`REDIS_ADDR=localhost:6381`.

---

## 8. Perintah yang sering dipakai

```bash
make status        # status + health container
make logs          # ikuti log
make restart       # restart container
make backup-db     # dump PostgreSQL ke ./backups
make reset-db CONFIRM=1
docker compose images   # image dan waktu build
docker system df        # pemakaian disk
```

---

## 9. Troubleshooting

| Gejala | Penyebab | Solusi |
|---|---|---|
| `role "lapor" does not exist` | volume dibuat dengan user lain | `make reset-db CONFIRM=1` |
| `password authentication failed` | `.env` beda dengan volume | samakan, atau reset volume |
| `database "lapor_kampus" does not exist` | `DB_NAME` beda | samakan dengan volume |
| `connection refused` | container belum siap | `docker compose ps`, tunggu healthy |
| `dial tcp ...:5432` | `DB_PORT` menunjuk Postgres lokal | ubah ke `5433` |
| `/health` 404 | route belum disambungkan (gap G1) | selesaikan milestone M0 |
| Kode tidak berubah di container | image belum di-build ulang | `make app-up` |
| `a branch named 'pablo' already exists` | branch lokal lama | `git switch main && git branch -D pablo` |
| `Permission denied` saat push | token akun lain | `gh auth status` lalu `gh auth login` |

Melihat role yang benar-benar ada di volume:

```bash
docker compose exec -T postgres psql -U postgres -c '\du'
```

---

## 10. Checklist sebelum membuka PR

- [ ] `make fmt` dijalankan
- [ ] `make lint` lulus
- [ ] `make test` lulus
- [ ] `go test -tags=integration ./tests/integration/...` bila menyentuh repository
- [ ] Hanya file milik sendiri yang berubah
- [ ] Deskripsi PR menjelaskan apa, mengapa, dan cara menguji
- [ ] Branch sudah di-merge dengan `origin/main` terbaru
