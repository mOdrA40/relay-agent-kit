# Relay — Reliable Webhook Delivery Platform

Untuk checkout Windows dengan RC2 dan jurnal aktif, lihat
[monitoring lokal dan soak test M21–M22](docs/runbooks/OBSERVATION.md).
Sebelum menilai v0.2.0 stable, baca [pemeriksaan M24 dan temuan audit](docs/release/M24.md).
Untuk menjaga izin checkout dan memeriksa folder induk, lihat [panduan ACL Windows](docs/runbooks/WINDOWS-ACL.md).

**Windows, pengiriman internal, dan backup terjadwal** — gunakan
[panduan instalasi laptop RC2](docs/release/LAPTOP-INSTALL.md).
Jika RC1 sudah aktif, periksa `.\relay.ps1 internal-status` dari checkout
lama. Hindari instalasi kedua. Paket standar memakai profil berbeda.

## Instalasi lokal dari nol

Di PowerShell dengan Git for Windows dan Docker Desktop, jalankan
`.\relay.ps1 setup` lalu `.\relay.ps1 doctor`. Semua perintah pengelolaan
lokal di bawah juga menerima bentuk `.\relay.ps1 <perintah>`.

Dari checkout ini dengan Docker Linux, Compose, GNU Make, Bash, OpenSSL
dan GNU coreutils, jalankan perintah berikut. Di Windows gunakan
`mingw32-make` dengan Git Bash di PATH dan Windows PowerShell.

```sh
make setup
make doctor
make tenant
make key
```

`setup` membuat instalasi terpisah di `.relay-local/`, menyiapkan volume
PostgreSQL, menjalankan migrasi dan menyalakan API di loopback. Simpan
UUID tenant untuk membuat key di terminal interaktif. Token ditampilkan
sekali. Worker lokal hanya melayani pemeriksaan kesehatan. Gunakan
`make stop`, `make start` atau `make restart` untuk mengelola layanan.
Lihat [panduan lokal](docs/runbooks/LOCAL.md) sebelum melakukan backup,
upgrade atau menggunakan database yang sudah ada. Jangan mencampur
instalasi ini dengan langkah Compose manual di bawah.

## Webhook antarservice Docker di laptop

Jalankan `.\relay.ps1 internal-setup` sekali dari source. Gunakan
`.relay-internal/services.json` dan `.\relay.ps1 internal-apply` untuk
menambah penerima HTTPS tanpa mengubah kode atau membangun ulang Relay.
Stack ini memakai database, tenant dan kunci sendiri di port API 8181.
Ikuti [contoh Payment, Orders dan Billing](docs/runbooks/INTERNAL.md)
untuk menyiapkan penerima, mengirim event dan memeriksa hasilnya.
Profil ini khusus lokal. Paket standar tetap menolak tujuan privat.

Contoh [penerima PostgreSQL](docs/runbooks/RECEIVER.md) menyimpan ID event
dan efek bisnis secara atomik. [Pemulihan internal](docs/runbooks/INTERNAL-RECOVERY.md)
mencakup database dan state privat Relay. Backup penuh menghentikan API
serta worker. Riwayat aplikasi penerima membutuhkan backup tersendiri.
Aktivasi produksi tetap memerlukan [bukti di lokasi target](docs/release/readiness.md).

Untuk [otomatisasi di satu laptop Windows](docs/runbooks/LAPTOP.md),
gunakan `.\relay.ps1 internal-enable` setelah setup internal, lalu
`.\deploy\laptop\tasks.ps1 install`. Periksa `.\relay.ps1 internal-status`.
Bangun peluncur Windows sesuai panduan sebelum memasang tugas. Watchdog
memeriksa setiap lima menit dan menunggu Docker dibuka manual. Backup terenkripsi
pukul 03.00 menjeda API dan worker sementara. `internal-stop` tetap
dihormati. Simpan arsip serta kunci pemulihan di media terpisah.

Untuk [jurnal Git lokal dan ekspor USB](docs/runbooks/JOURNAL.md),
gunakan profil internal pada instalasi dengan daftar rute kosong. Sinkronisasi
mengikuti cabang lokal `dev` tanpa memasang hook atau menghubungi remote.

## Mencoba v0.2.0-rc.2

Untuk memeriksa paket di laptop, jalankan `make release-smoke` dari
checkout bersih dengan Go 1.27.5, Docker Linux, GNU Make, shell POSIX,
tar, unzip dan sha256sum. Di Windows gunakan `mingw32-make release-smoke`
dengan utilitas Git Bash di PATH. Tes membuat PostgreSQL sementara
dan menjalankan API dalam container tanpa akses jaringan eksternal.

- `make release` membuat ZIP standar Linux dan Windows amd64, kit laptop
  Windows terpisah dan SHA256SUMS
  di `dist/v0.2.0-rc.2/`. Pembuatan paket saja tidak memerlukan Docker.
- `make release-check` membandingkan hasil build ulang. Paket yang sudah
  ada tidak ditimpa. Jika berbeda, gunakan checkout bersih untuk menyelidiki.
- [Panduan instalasi](docs/release/INSTALL.md) mencakup verifikasi checksum
  dan versi. [Contoh Go](examples/publish/README.md) mencoba dua POST
  dengan kunci idempotensi yang sama. [Catatan rilis](docs/release/rc.md)
  menjelaskan batas dukungan dan langkah sebelum distribusi.

[Audit M11](docs/release/readiness.md) merangkum bukti M0–M10 dan syarat
sebelum menerima trafik pelanggan. Uji lokal belum membuktikan kapasitas
HTTPS di jaringan tujuan atau pemulihan jika seluruh laptop hilang.

Compose lokal menjalankan worker dalam mode pemeriksaan kesehatan. Untuk staging dan produksi, gunakan [panduan produksi M8](docs/runbooks/PRODUCTION.md) dan [Compose terpisah](compose.production.yaml). Siapkan PostgreSQL dengan TLS, file kredensial per role, proxy TLS dan firewall egress sebelum mengaktifkan pengiriman. [ADR-0002](docs/adr/0002-production.md) menjelaskan batas tanggung jawab operator.

## Monitoring dan pemulihan di laptop

Jalankan `make monitoring-check` untuk memeriksa aturan Prometheus dan
`make recovery` untuk menguji backup terenkripsi serta pemulihan ke
cluster PostgreSQL baru. Di Windows gunakan `mingw32-make` dengan Git Bash
di PATH. Tes memakai data sintetis dan memeriksa pengiriman HTTPS dari
antrean setelah restore. Tes tidak memasang jadwal backup atau menyentuh
database milik pengguna.

Lihat [runbook M10](docs/runbooks/RECOVERY.md), [aturan alert](deploy/monitoring/),
[dashboard Grafana](deploy/dashboards/) dan [ADR-0004](docs/adr/0004-recovery.md).

## Staging HTTPS di laptop

Jalankan `make staging` dari root proyek dengan Docker Linux, GNU Make dan
shell POSIX. Di Windows gunakan `mingw32-make staging` dengan Git Bash di
PATH. Build pertama memerlukan image dan modul yang dipatok. Tidak perlu
menyiapkan kredensial pelanggan, membuka port atau memasang CA di host.

Tes berjalan tanpa jaringan eksternal. Satu event menghasilkan enam
delivery, tujuh attempt dan empat permintaan HTTPS bertanda tangan.
Dua delivery berhasil dan empat sengaja ditolak. [Panduan M9](docs/TESTING.md#m9-local-https-staging)
menjelaskan pemeriksaan serta batas bukti ini. Profil produksi dan Compose
lokal tidak berubah.

## Menjalankan Relay secara lokal

Gunakan Docker dengan container Linux, Compose yang mendukung `!override`, OpenSSL dan shell POSIX. Jalankan dari root proyek. Contoh ini membuat kredensial acak untuk database baru dan menolak menimpa file yang ada. Untuk volume M0, ikuti [panduan upgrade](docs/runbooks/OPERATIONS.md) terlebih dahulu.

```sh
( set -euC
  umask 077
  {
    for name in POSTGRES_PASSWORD MIGRATION_PASSWORD API_PASSWORD ADMIN_PASSWORD; do
      password=$(openssl rand -hex 32)
      printf '%s=%s\n' "$name" "$password"
    done
    printf 'RELAY_MASTER_KEY_ID=local-1\n'
    printf 'RELAY_MASTER_KEY_B64='
    openssl rand -base64 32
  } > .env
)
docker compose config -q
docker compose build migrate
docker compose up -d --wait --wait-timeout 90 api worker
make smoke
docker compose run --rm --no-deps admin tenant create "Toko lokal"
```

Salin UUID tenant ke perintah berikut. Jalankan di terminal interaktif. Perintah `key create` menampilkan UUID key dan token `rlk_` satu kali, dipisahkan spasi. Simpan token secara aman.

```sh
docker compose run --rm --no-deps admin key create TENANT_UUID
docker compose run --rm --no-deps admin endpoint rotate-secret TENANT_UUID ENDPOINT_UUID
docker compose run --rm --no-deps admin key revoke TENANT_UUID KEY_UUID
```

Gunakan rotasi hanya untuk endpoint yang sudah ada dan cabut key saat tidak lagi diperlukan. CLI menolak pembuatan key dan rotasi bila stdout bukan terminal. Bila hasil tidak diterima setelah commit, cabut key terkait atau rotasi ulang secret.

### API lokal

Kirim `Authorization: Bearer <token>` ke `http://127.0.0.1:8080`. Gunakan hanya kredensial uji lokal. Untuk deployment, terminasi TLS di reverse proxy tepercaya wajib. [Kontrak HTTP](docs/contracts/API.md) merinci bentuk respons dan error.

| Metode | Path | Hasil |
|---|---|---|
| POST | /v1/endpoints | 201 dan signing secret sekali |
| GET | /v1/endpoints?limit=50 | 200 dengan items dan next_cursor |
| GET | /v1/endpoints/{id} | 200 tanpa secret |
| DELETE | /v1/endpoints/{id} | 204, menonaktifkan tanpa menghapus riwayat |
| POST | /v1/events | 202 setelah event dan seluruh delivery tersimpan |
| GET | /v1/events/{id} | Metadata event tanpa payload |
| GET | /v1/deliveries | Daftar delivery dengan filter opsional `state` dan `event_id` |
| GET | /v1/deliveries/{id} | Metadata delivery |
| GET | /v1/deliveries/{id}/attempts | Riwayat percobaan. Kosong sampai ada klaim |
| POST | /v1/deliveries/{id}/replay | 202 untuk generasi baru dari delivery mati terbaru pada endpoint aktif |

Gunakan `GET /v1/deliveries?state=dead` untuk menemukan pekerjaan mati. Kirim `Idempotency-Key` dan body kosong atau `{}` saat meminta replay. Replay mempertahankan ID event dan riwayat generasi lama. Kuota bersama mencakup 1.000 publish atau replay baru per menit UTC dan 10.000 delivery aktif per tenant. HTTP 429 karena batas per menit menyertakan `Retry-After`.

Untuk publish, kirim `Idempotency-Key` bersama JSON seperti `{"type":"order.created","data":{"order_id":"ord_123"}}`. Simpan kunci dan byte request untuk percobaan ulang. Kunci dan body yang sama mengembalikan ID dan jumlah delivery semula. Perubahan byte, termasuk spasi, menghasilkan 409 untuk kunci yang sama. Event tanpa endpoint yang cocok tetap mendapat 202 dengan `delivery_count: 0`.

Contoh body POST dengan `Content-Type: application/json`. Ganti host dengan domain publik yang Anda kelola. Registrasi tidak melakukan resolusi DNS atau pengiriman HTTP.

```json
{"url":"https://hooks.relay-demo.com/orders","event_types":["order.created"]}
```

API hanya menerima HTTPS port 443 sebagai tujuan. Maksimal 50 tipe unik per endpoint dan 100 endpoint aktif per tenant. URL bersifat permanen. Untuk menggantinya, daftarkan endpoint baru lalu nonaktifkan yang lama. Simpan `signing_secret` dari respons 201. Jangan meletakkan kredensial di URL karena metadata URL bisa dibaca kembali oleh tenant.

Compose tidak memublikasikan PostgreSQL atau listener kesehatan. Di loopback setiap container, `/healthz` menandakan proses hidup. `/readyz` pada API memeriksa DB dan migrasi M5, sedangkan worker lokal tetap 503. Hentikan stack dengan `docker compose down`. Pertahankan `.env`, master key, dan volume database untuk penggunaan berikutnya.


## Verifikasi

Periksa readiness dan metrik API dari dalam container dengan `docker compose exec api /bin/relay-api readycheck` dan `docker compose exec api /bin/relay-api metricscheck`. Keduanya menggunakan listener privat. Untuk melihat estimasi cleanup tanpa menghapus data, jalankan `docker compose run --rm admin cleanup --tenant TENANT_UUID`. Masa retensi minimum 168 jam.

`make test-integration` menguji antrean dan siklus delivery dengan PostgreSQL nyata serta transport simulasi di database sementara. Cara menyiapkan role worker saat upgrade tercantum di [runbook](docs/runbooks/OPERATIONS.md).

```sh
docker build --target tools -t relay-tools:m0 .
MSYS_NO_PATHCONV=1 docker run --rm -v "$(pwd):/src" relay-tools:m0 make check
make test-integration
```

Di PowerShell gunakan `docker run --rm -v "${PWD}:/src" relay-tools:m0 make check`. Untuk Git Bash di Windows gunakan `$(pwd -W)` sebagai path host bila Docker memerlukan path Windows. Image tools ditujukan untuk Linux amd64. Pengujian integrasi memerlukan Go 1.27.5, GNU Make, sh, curl, OpenSSL, Docker dan Compose di host. Testcontainers menguji PostgreSQL 18.7, lalu Compose menguji proses sebenarnya di proyek terpisah dengan database tmpfs.

Untuk menjalankan `make generate` atau `make check` langsung di host, gunakan versi di [dependency-lock](docs/dependency-lock.md), utilitas shell POSIX dan compiler C 64-bit untuk race. Di Windows gunakan `mingw32-make` bila `make` tidak tersedia, tambahkan Git usr/bin ke PATH dan set `MSYS_NO_PATHCONV=1` untuk smoke. Pastikan bin Go 1.27.5 berada di depan Go lama di PATH agar govulncheck membaca versi yang benar.

## Release candidate

M7.1 mencakup [144 pengujian dengan signing aktif](docs/release/benchmark.md#m71-signed-matrix).
Tiga uji dua menit mencapai 1.000 event/detik untuk satu endpoint normal
dan payload 1 KiB dengan p95 publish 16,55–38,42 ms. Pada 51 uji,
antrean masih tersisa setelah 120 detik, termasuk seluruh uji normal
dengan lima endpoint di 1.000 event/detik. Uji lama 30 menit melewati
proses signing. Receiver disimulasikan pada seluruh benchmark.

Compose lokal menjalankan worker hanya untuk pemeriksaan kesehatan.
Sebelum mengaktifkan `relay-worker dispatch`, verifikasi kebijakan jaringan,
rahasia, pemulihan database, dan kapasitas HTTPS di lingkungan tujuan.

- Jalankan `make check`, `make test-fuzz`, dan `make test-integration`. Jalankan juga suite integrasi PostgreSQL dengan race detector. Detail cakupan ada di [verifikasi rilis](docs/release/verification.md).
- Reproduksi beban sintetis dengan `make bench` dan k6 versi yang dipatok. Lihat [hasil benchmark](docs/release/benchmark.md) dan [panduan benchmark](bench/README.md).
- Sebelum aktivasi, siapkan firewall egress, TLS, pemisahan role DB, backup terenkripsi, dan uji restore sesuai [runbook](docs/runbooks/OPERATIONS.md).

Relay dapat mengirim ulang event setelah hasil yang ambigu. Receiver perlu
deduplikasi dengan ID event yang stabil. Satu PostgreSQL tetap menjadi titik
kegagalan tunggal. Fairness antrean bersifat best effort, dan rotasi key tidak
menyediakan dua tanda tangan dari sender. Hasil benchmark lokal berlaku untuk
fixture dan konfigurasi yang diukur.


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
