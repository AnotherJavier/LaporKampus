#!/usr/bin/env bash
# Demo end-to-end LaporKampus untuk N3 (FR-10, FR-11, FR-13).
#
# Prasyarat:
#   - Postgres, Mongo, Redis hidup (`make up`)
#   - migrasi sudah diterapkan (`make migrate-up`)
#   - server berjalan dengan worker (`make run`)
#   - admin awal sudah di-seed (lihat `make seed` dan README)
#   - curl + jq terpasang
#
# Pemakaian:
#   bash scripts/demo.sh
#   BASE_URL=http://localhost:3000/api/v1 bash scripts/demo.sh
#
# Script hanya menambah data demo (user/kategori/tiket) dan tidak menghapus
# apa pun. Jalankan berulang aman karena setiap akun memakai sufiks unik.

set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:3000/api/v1}"
DEMO_ADMIN_USERNAME="${DEMO_ADMIN_USERNAME:-admin}"
DEMO_ADMIN_PASSWORD="${DEMO_ADMIN_PASSWORD:-Admin12345}"
DEMO_PASSWORD="${DEMO_PASSWORD:-Rahasia123}"
DEMO_RATELIMIT="${DEMO_RATELIMIT:-1}"
SUFFIX="${DEMO_SUFFIX:-$(date +%s)}"

LAST_STATUS=""
LAST_BODY=""

die() {
  printf '\nGAGAL: %s\n' "$1" >&2
  exit 1
}

ok() {
  printf '  OK  %s\n' "$1" >&2
}

step() {
  printf '\n== %s ==\n' "$1"
}

json() {
  jq -r "$1" <<<"$LAST_BODY"
}

call() {
  local method="$1" path="$2" token="${3:-}" payload="${4:-}"
  local -a args=(-sS -X "$method" "$BASE_URL$path" -H "Accept: application/json")
  [[ -n "$token" ]] && args+=(-H "Authorization: Bearer $token")
  if [[ -n "$payload" ]]; then
    args+=(-H "Content-Type: application/json" -d "$payload")
  fi

  local response
  if ! response="$(curl "${args[@]}" -w $'\n%{http_code}')"; then
    die "curl gagal: $method $path"
  fi
  LAST_STATUS="${response##*$'\n'}"
  LAST_BODY="${response%$'\n'*}"
}

expect_status() {
  local want="$1" label="$2"
  if [[ "$LAST_STATUS" != "$want" ]]; then
    die "$label: HTTP $LAST_STATUS (ingin $want): $LAST_BODY"
  fi
  ok "$label"
}

expect_code() {
  local want_status="$1" want_code="$2" label="$3"
  if [[ "$LAST_STATUS" != "$want_status" ]]; then
    die "$label: HTTP $LAST_STATUS (ingin $want_status): $LAST_BODY"
  fi
  local code
  code="$(json '.code')"
  if [[ "$code" != "$want_code" ]]; then
    die "$label: code '$code' (ingin '$want_code'): $LAST_BODY"
  fi
  ok "$label"
}

expect_eq() {
  local got="$1" want="$2" label="$3"
  if [[ "$got" != "$want" ]]; then
    die "$label: dapat '$got', ingin '$want'"
  fi
  ok "$label"
}

login() {
  local username="$1" password="$2"
  call POST "/auth/login" "" \
    "$(jq -nc --arg u "$username" --arg p "$password" '{username:$u,password:$p}')"
  expect_status 200 "login $username"
  json '.data.access_token'
}

wait_unread() {
  local token="$1" minimum="$2" label="$3" count=0 i
  for i in $(seq 1 25); do
    call GET "/notifications/unread-count" "$token"
    [[ "$LAST_STATUS" == "200" ]] || die "$label: HTTP $LAST_STATUS: $LAST_BODY"
    count="$(json '.data.count')"
    if (( count >= minimum )); then
      ok "$label (unread=$count, ${i}s)"
      return 0
    fi
    sleep 1
  done
  die "$label: unread tetap $count setelah 25 detik (worker/relay berjalan?)"
}

command -v curl >/dev/null || die "curl tidak ditemukan"
command -v jq >/dev/null || die "jq tidak ditemukan"

printf 'Demo N3 LaporKampus\n'
printf 'Base URL : %s\n' "$BASE_URL"
printf 'Sufiks   : %s\n' "$SUFFIX"

step "1. Kesehatan layanan"
call GET "/health"
expect_status 200 "health"
call GET "/readyz"
expect_status 200 "readyz (Postgres + Mongo siap)"

step "2. Login admin dan siapkan akun demo"
if ! call POST "/auth/login" "" \
  "$(jq -nc --arg u "$DEMO_ADMIN_USERNAME" --arg p "$DEMO_ADMIN_PASSWORD" \
    '{username:$u,password:$p}')"; then
  die "tidak dapat menghubungi server"
fi
if [[ "$LAST_STATUS" != "200" ]]; then
  printf '\nAdmin demo belum bisa login (%s). Buat admin awal lebih dulu:\n' "$LAST_STATUS"
  printf '  SEED_ADMIN_USERNAME=%s SEED_ADMIN_EMAIL=admin@kampus.ac.id SEED_ADMIN_PASSWORD=%s make seed\n' \
    "$DEMO_ADMIN_USERNAME" "$DEMO_ADMIN_PASSWORD"
  die "login admin gagal: $LAST_BODY"
fi
ADMIN_TOKEN="$(json '.data.access_token')"
ok "login admin ($DEMO_ADMIN_USERNAME)"

AGENT_USERNAME="demo.agen.$SUFFIX"
SUPERVISOR_USERNAME="demo.sup.$SUFFIX"
MHS_USERNAME="demo.mhs.$SUFFIX"

call POST "/users" "$ADMIN_TOKEN" \
  "$(jq -nc --arg u "$AGENT_USERNAME" --arg p "$DEMO_PASSWORD" \
    '{username:$u,email:($u+"@kampus.ac.id"),password:$p,role:"agen"}')"
expect_status 201 "buat akun agen"
AGENT_ID="$(json '.data.id')"

call POST "/users" "$ADMIN_TOKEN" \
  "$(jq -nc --arg u "$SUPERVISOR_USERNAME" --arg p "$DEMO_PASSWORD" \
    '{username:$u,email:($u+"@kampus.ac.id"),password:$p,role:"supervisor"}')"
expect_status 201 "buat akun supervisor"
SUPERVISOR_ID="$(json '.data.id')"

call POST "/auth/register" "" \
  "$(jq -nc --arg u "$MHS_USERNAME" --arg p "$DEMO_PASSWORD" \
    '{username:$u,email:($u+"@kampus.ac.id"),password:$p}')"
expect_status 201 "registrasi mahasiswa"
MHS_ID="$(json '.data.id')"

AGENT_TOKEN="$(login "$AGENT_USERNAME" "$DEMO_PASSWORD")"
SUPERVISOR_TOKEN="$(login "$SUPERVISOR_USERNAME" "$DEMO_PASSWORD")"
MHS_TOKEN="$(login "$MHS_USERNAME" "$DEMO_PASSWORD")"

step "3. Admin membuat kategori SLA 24 jam"
call POST "/categories" "$ADMIN_TOKEN" \
  "$(jq -nc --arg n "Demo N3 $SUFFIX" \
    '{name:$n,description:"Kategori untuk demo integrasi N3",sla_hours:24}')"
expect_status 201 "buat kategori"
CATEGORY_ID="$(json '.data.id')"

step "4. Mahasiswa membuat tiket (FR-10 outbox)"
call POST "/tickets" "$MHS_TOKEN" \
  "$(jq -nc --argjson c "$CATEGORY_ID" --arg s "Demo N3 $SUFFIX" \
    '{category_id:$c,subject:$s,description:"Tiket demo end-to-end FR-10/11/13 dari skrip N3",priority:"NORMAL"}')"
expect_status 201 "buat tiket"
TICKET_ID="$(json '.data.id')"
TICKET_CODE="$(json '.data.code')"
printf '  Tiket: %s (id=%s)\n' "$TICKET_CODE" "$TICKET_ID"

# Outbox -> relay -> Asynq -> notification:send berjalan asinkron.
wait_unread "$SUPERVISOR_TOKEN" 1 "notifikasi tiket baru sampai ke supervisor"

step "5. Supervisor menugaskan tiket ke agen"
call POST "/tickets/$TICKET_ID/assign" "$SUPERVISOR_TOKEN" \
  "$(jq -nc --argjson a "$AGENT_ID" '{assignee_id:$a}')"
expect_status 200 "assign tiket"
expect_eq "$(json '.data.assignee_id')" "$AGENT_ID" "assignee sesuai"
wait_unread "$AGENT_TOKEN" 1 "notifikasi penugasan sampai ke agen"

step "6. Percakapan tiket (FR-7/FR-10)"
call POST "/tickets/$TICKET_ID/messages" "$AGENT_TOKEN" \
  '{"body":"Halo, saya agen yang akan menangani tiket ini."}'
expect_status 201 "agen mengirim pesan"
call GET "/tickets/$TICKET_ID/messages" "$MHS_TOKEN"
expect_status 200 "mahasiswa membaca pesan"
MESSAGE_COUNT="$(json '.data | length')"
(( MESSAGE_COUNT >= 1 )) || die "pesan tidak terlihat oleh pemohon"
ok "pesan terlihat oleh pemohon (jumlah=$MESSAGE_COUNT)"

step "7. Siklus status sampai RESOLVED"
call PATCH "/tickets/$TICKET_ID/status" "$AGENT_TOKEN" '{"status":"IN_PROGRESS"}'
expect_status 200 "ASSIGNED -> IN_PROGRESS"
call PATCH "/tickets/$TICKET_ID/status" "$AGENT_TOKEN" '{"status":"WAITING_USER"}'
expect_status 200 "IN_PROGRESS -> WAITING_USER"
call PATCH "/tickets/$TICKET_ID/status" "$MHS_TOKEN" '{"status":"IN_PROGRESS"}'
expect_status 200 "WAITING_USER -> IN_PROGRESS (balasan pemohon)"
call PATCH "/tickets/$TICKET_ID/status" "$AGENT_TOKEN" '{"status":"RESOLVED"}'
expect_status 200 "IN_PROGRESS -> RESOLVED"

step "8. Mahasiswa mengisi CSAT (FR-8)"
call POST "/tickets/$TICKET_ID/csat" "$MHS_TOKEN" \
  '{"score":5,"comment":"Pelayanan cepat dan jelas."}'
expect_status 201 "kirim CSAT"
call POST "/tickets/$TICKET_ID/csat" "$MHS_TOKEN" '{"score":4,"comment":"Kirim ulang."}'
expect_code 409 "CSAT_ALREADY_SUBMITTED" "CSAT ganda ditolak"

step "9. Eskalasi manual (FR-11)"
call POST "/tickets" "$MHS_TOKEN" \
  "$(jq -nc --argjson c "$CATEGORY_ID" --arg s "Demo eskalasi $SUFFIX" \
    '{category_id:$c,subject:$s,description:"Tiket kedua untuk demo eskalasi manual FR-11",priority:"NORMAL"}')"
expect_status 201 "buat tiket kedua"
ESCALATION_TICKET_ID="$(json '.data.id')"
DUE_BEFORE="$(json '.data.due_at')"

call POST "/tickets/$ESCALATION_TICKET_ID/escalate" "$SUPERVISOR_TOKEN" \
  '{"reason":"Demo FR-11: pelanggan menunggu lebih dari satu hari"}'
expect_status 200 "eskalasi manual oleh supervisor"
expect_eq "$(json '.data.ticket.priority')" "HIGH" "prioritas naik ke HIGH"
expect_eq "$(json '.data.ticket.due_at')" "$DUE_BEFORE" "due_at tidak berubah"

call POST "/tickets/$ESCALATION_TICKET_ID/escalate" "$SUPERVISOR_TOKEN" \
  '{"reason":"Demo FR-11: percobaan eskalasi kedua dalam cooldown"}'
expect_code 409 "ESCALATION_COOLDOWN" "cooldown eskalasi manual menolak permintaan kedua"

step "10. Dasbor SLA dan CSAT (FR-13)"
call GET "/dashboard/summary" "$SUPERVISOR_TOKEN"
expect_status 200 "ringkasan dasbor supervisor"
SLA_RESOLVED="$(json '.data.sla.resolved')"
SLA_ON_TIME="$(json '.data.sla.on_time')"
CSAT_REVIEWS="$(json '.data.csat.reviews')"
CSAT_AVERAGE="$(json '.data.csat.average')"
(( SLA_RESOLVED >= 1 )) || die "dasbor tidak menghitung tiket selesai"
(( CSAT_REVIEWS >= 1 )) || die "dasbor tidak menghitung review CSAT"
printf '  SLA: resolved=%s on_time=%s · CSAT: reviews=%s rata-rata=%s\n' \
  "$SLA_RESOLVED" "$SLA_ON_TIME" "$CSAT_REVIEWS" "$CSAT_AVERAGE"

call GET "/dashboard/agents" "$SUPERVISOR_TOKEN"
expect_status 200 "kinerja agen"
ok "baris agen: $(json '.data | length')"

step "11. Notifikasi in-app: baca satu (FR-10)"
call GET "/notifications" "$AGENT_TOKEN"
expect_status 200 "daftar notifikasi agen"
UNREAD_BEFORE="$(json '[.data[] | select(.read_at == null)] | length')"
(( UNREAD_BEFORE >= 1 )) || die "agen tidak punya notifikasi belum dibaca"
NOTIFICATION_ID="$(json '.data[0].id')"
call POST "/notifications/$NOTIFICATION_ID/read" "$AGENT_TOKEN"
expect_status 200 "tandai satu notifikasi dibaca"
call GET "/notifications/unread-count" "$AGENT_TOKEN"
expect_status 200 "hitung unread setelah ditandai"
UNREAD_AFTER="$(json '.data.count')"
expect_eq "$UNREAD_AFTER" "$(( UNREAD_BEFORE - 1 ))" "unread berkurang satu"

step "12. Rate limit login (F13)"
if [[ "$DEMO_RATELIMIT" != "1" ]]; then
  printf '  LEWATI (DEMO_RATELIMIT=%s)\n' "$DEMO_RATELIMIT"
else
  LOGIN_STATUS=""
  for _ in $(seq 1 7); do
    call POST "/auth/login" "" \
      "$(jq -nc --arg u "tidak.ada.$SUFFIX" '{username:$u,password:"salah"}')"
    LOGIN_STATUS="$LAST_STATUS"
  done
  if [[ "$LOGIN_STATUS" == "429" ]]; then
    ok "permintaan berlebih dijawab 429"
    HEADER_FILE="$(mktemp)"
    trap 'rm -f "$HEADER_FILE"' EXIT
    curl -sS -D "$HEADER_FILE" -o /dev/null -X POST "$BASE_URL/auth/login" \
      -H "Content-Type: application/json" \
      -d "$(jq -nc --arg u "tidak.ada.$SUFFIX" '{username:$u,password:"salah"}')" || true
    grep -iE '^(retry-after|x-ratelimit)' "$HEADER_FILE" | sed 's/^/  /' || true
    if grep -qi '^x-ratelimit' "$HEADER_FILE"; then
      ok "header X-RateLimit-* dan Retry-After tersedia"
    else
      die "429 tanpa header X-RateLimit-* (Redis mati? limiter fail-open?)"
    fi
  else
    die "rate limit tidak aktif: permintaan terakhir HTTP $LOGIN_STATUS (periksa Redis dan RATE_LIMIT_ENABLED)"
  fi
fi

step "Selesai"
printf 'Semua langkah demo N3 berhasil.\n'
printf 'Tiket utama : %s (id=%s)\n' "$TICKET_CODE" "$TICKET_ID"
printf 'Akun demo   : %s / %s / %s\n' "$MHS_USERNAME" "$AGENT_USERNAME" "$SUPERVISOR_USERNAME"
printf 'Kata sandi  : %s\n' "$DEMO_PASSWORD"
