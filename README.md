# Relay — Reliable Webhook Delivery Platform

Fondasi M0 menyediakan tiga program Go. `relay-api` dan `relay-worker` hanya melayani pemeriksaan kesehatan privat. `relay-admin migrate` menjalankan migrasi awal Goose. Belum ada endpoint bisnis, tenant, pemrosesan antrean, atau pengiriman webhook.

## Menjalankan M0 secara lokal

Gunakan Docker dengan container Linux, Compose yang mendukung `!override`, OpenSSL dan shell POSIX, misalnya Git Bash. Jalankan dari root proyek. Contoh ini membuat kredensial lokal sekali dan menolak menimpa file yang ada.

```sh
( set -euC
  umask 077
  db=$(openssl rand -hex 32)
  migration=$(openssl rand -hex 32)
  printf 'POSTGRES_PASSWORD=%s\nMIGRATION_PASSWORD=%s\n' "$db" "$migration" > .env
)
docker compose config -q
docker compose build migrate
docker compose up -d --wait --wait-timeout 90 api worker
docker compose ps -a
docker compose logs migrate
make smoke
docker compose down
```

Compose membuat database persisten tanpa port publik. Simpan `.env` bersama lingkungan lokal. Mengganti isi file tidak mengubah password role dalam volume yang sudah ada. Hindari mencetak konfigurasi terurai yang memuat rahasia. Hanya migrator menerima URL database. Koneksi tanpa TLS dalam contoh ini terbatas pada jaringan internal Compose lokal.

Status `healthy` hanya menandakan proses hidup. Di dalam masing-masing container, `GET /healthz` memberi 200 dan `GET /readyz` selalu 503 sampai ada pemeriksaan database dan migrasi. Untuk mencoba di host, jalankan `go run ./cmd/relay-api` lalu akses `http://127.0.0.1:9090/healthz`. Gunakan `RELAY_METRICS_ADDR=127.0.0.1:9091` untuk worker bila keduanya berjalan di host. CLI mandiri memerlukan `DATABASE_URL` khusus migrasi dan perintah `go run ./cmd/relay-admin migrate`.

## Verifikasi

```sh
docker build --target tools -t relay-tools:m0 .
MSYS_NO_PATHCONV=1 docker run --rm -v "$(pwd):/src" relay-tools:m0 make check
make test-integration
```

Di PowerShell gunakan `docker run --rm -v "${PWD}:/src" relay-tools:m0 make check`. Untuk Git Bash di Windows gunakan `$(pwd -W)` sebagai path host bila Docker memerlukan path Windows. Image tools ditujukan untuk Linux amd64. Pengujian integrasi menggunakan GNU Make, sh, OpenSSL, Docker dan Compose di host. Ia membuat proyek terpisah dengan PostgreSQL di tmpfs, memeriksa migrasi dua kali, menjalankan smoke test dan menghentikan container uji.

Untuk menjalankan `make generate` atau `make check` langsung di host, gunakan versi di [dependency-lock](docs/dependency-lock.md), utilitas shell POSIX dan compiler C 64-bit untuk race. Di Windows gunakan `mingw32-make` bila `make` tidak tersedia, tambahkan Git usr/bin ke PATH dan set `MSYS_NO_PATHCONV=1` untuk smoke. Pastikan bin Go 1.27.5 berada di depan Go lama di PATH agar govulncheck membaca versi yang benar. Target `bench` belum tersedia sampai M7.


## Target

Self-hosted service: publish event, fan-out ke endpoint HTTPS, durable at-least-once delivery, retry, dead-letter/replay, tenant isolation, webhook signing, SSRF defense, metrics. Tidak menjanjikan exactly-once, strict ordering, atau HA database. Tidak ada frontend wajib, Kafka, Redis, Kubernetes, atau payment integration pada MVP.

## Peta file

- `AGENTS.md`: aturan permanen untuk semua agent.
- `PLAN.md`: milestone, dependensi, acceptance criteria.
- `PROGRESS.md`: status milestone dan bukti pengujian.
- `START-HERE.md`: prompt kickoff, lanjut, dan audit.
- `docs/ARCHITECTURE.md`: invariants, data flow, queue state machine.
- `docs/STACK.md`: dependency policy, library dan dokumentasi upstream.
- `docs/DATA-MODEL.md`: schema, constraints, transaction boundaries.
- `docs/SECURITY.md`: threat model, secrets, outbound HTTP.
- `docs/contracts/API.md` + `openapi.yaml`: API contract dan semantics.
- `docs/TESTING.md`: test matrix, performance gates.
- `docs/runbooks/OPERATIONS.md`: konfigurasi, release, pemulihan.
- `docs/adr/0001-core-decisions.md`: accepted architectural choices.
- `.agents/skills/`: 6 skill lokal yang dapat dirujuk dengan `$nama-skill`.
