# Webhook antarservice pada Docker lokal

Profil M14 untuk data sintetis. Semua langkah dijalankan dari root
checkout tepercaya. Gunakan Docker Linux, Compose v2, Git Bash, OpenSSL,
GNU coreutils dan Go 1.27.5 untuk contoh. Di PowerShell gunakan
`.\relay.ps1 internal-setup` dan pola yang sama untuk perintah lain.
Di Bash gunakan `make internal-setup` atau `bash deploy/local/relay.sh internal-setup`.
Tidak perlu VPS, sertifikat publik, instalasi CA di host atau perubahan WSL.

## Instalasi satu kali

1. Jalankan `internal-setup`. Port default API adalah `127.0.0.1:8181`.
   Jika bentrok, atur `RELAY_SETUP_PORT` dan/atau `RELAY_SETUP_OCTET`
   sebelum instalasi pertama. Nilai oktet 82 memilih `172.30.82.0/24`
   sebagai pengganti `172.30.80.0/24`. Jangan edit `compose.env`.
2. Jalankan `internal-tenant` dan masukkan nama penerbit, misalnya Payment.
   Simpan UUID tenant. Jalankan `internal-key` di terminal interaktif
   dengan UUID tersebut. Simpan hanya token dalam file privat di luar
   checkout, ACL pengguna sendiri atau mode 0600. Simpan UUID key untuk
   `internal-revoke`. Jangan masukkan token ke argumen perintah.
3. Jalankan `internal-cert` dan masukkan `orders`. Sertifikat server
   berlaku 90 hari. CA lokal berlaku 365 hari dan tidak dipasang ke host.
   Catat tanggal kedaluwarsa. Perintah ini menolak penimpaan.
4. Ganti isi `.relay-internal/services.json` dengan JSON UTF-8 tanpa BOM
   berikut setelah mengganti TENANT_UUID dengan UUID dari langkah 2.

```json
[
  {
    "tenant_id": "TENANT_UUID",
    "url": "https://orders.relay.internal/hooks",
    "ip": "172.30.80.10",
    "event_types": ["payment.success", "payment.failed", "payment.batch"]
  }
]
```

Jalankan `internal-apply`, lalu `internal-list`. Tiap baris menunjukkan
UUID tenant, hostname dan UUID endpoint. Hanya operator yang boleh
mengubah daftar. API internal mengembalikan 405 pada POST dan DELETE
endpoint. API key menentukan tenant saat menerbitkan event dan membaca
status. Jangan menggunakan key dari instalasi standar.

## Hubungkan penerima

Gunakan nama jaringan yang dicetak `internal-doctor`. Pada Compose milik
service sendiri, tambahkan jaringan eksternal berikut. Ganti nama proyek,
jalur absolut dan UUID. Arahkan server HTTPS ke file di /tls, dengarkan
port 443, dan baca kunci tanda tangan dari /run/receiver/secret. Proses
harus punya izin membaca file privat. Jangan memasang seluruh direktori
state, kunci CA atau direktori tenant.

```yaml
services:
  orders:
    image: my-orders:local
    networks:
      receivers:
        ipv4_address: 172.30.80.10
        aliases: [orders.relay.internal]
    volumes:
      - /ABS/.relay-internal/tls/orders:/tls:ro
      - /ABS/.relay-internal/keys/TENANT_UUID/ENDPOINT_UUID:/run/receiver:ro
networks:
  receivers:
    external: true
    name: PROJECT_receivers
```

Penerima harus memverifikasi [tanda tangan](../SECURITY.md) atas byte
asli, membatasi umur timestamp, menyimpan Webhook-Id dan perubahan
bisnis dalam satu transaksi, lalu merespons 2xx. Duplikasi dan perubahan
urutan dapat terjadi. Jangan memasang penerima yang tidak dipercaya.
Untuk penerbit yang berjalan di container, gunakan koneksi terkontrol
ke jaringan ingress proyek dan alamat `http://api:8080` dari jaringan
tersebut. Jangan hubungkan penerbit ke jaringan database. Gunakan hanya
laptop terisolasi karena koneksi API contoh memakai HTTP.

## Coba dengan contoh bawaan

Di Git Bash atau Bash, sesuaikan UUID dan lokasi file. Build berikut
hanya membuat contoh penerima satu kali. Gunakan image yang sama untuk
Billing. Setiap penerima menggunakan [database terpisah](RECEIVER.md)
untuk menyimpan ID event dan efek bisnis dalam satu transaksi.

```bash
tenant=TENANT_UUID
project=$(sed -n 's/^COMPOSE_PROJECT_NAME=//p' .relay-internal/compose.env)
docker build -f examples/internal/receiver/Dockerfile -t "$project-receiver" .
bash examples/internal/receiver.sh orders "$tenant" 172.30.80.10
export RELAY_EXAMPLE_TOKEN_FILE="$HOME/.relay-test/internal-token"
export RELAY_INTERNAL_PORT=8181
go run ./examples/internal/payment payment.success demo-1
docker logs "$project-orders"
```

Hasil publish berisi ID event dan jumlah tujuan. HTTP 202 berarti data
tersimpan. Periksa `GET /v1/deliveries?event_id=UUID` menggunakan bearer
token yang sama sampai state `succeeded`. Contoh Orders sengaja merespons
503 sekali untuk payment.success. Log akan menunjukkan signed, retry,
signed dan applied. Gunakan key yang sama untuk mengulang request identik.
Untuk menguji kegagalan permanen, kirim payment.failed dengan key baru.
Ikuti [kontrak replay](../contracts/API.md) untuk delivery dead.

## Tambah Billing tanpa rebuild Relay

Jalankan `internal-cert` dengan nama `billing`. Pertahankan entri Orders
dan tambahkan objek berikut sebagai elemen kedua array, dipisahkan koma.

```json
{
  "tenant_id": "TENANT_UUID",
  "url": "https://billing.relay.internal/hooks",
  "ip": "172.30.80.11",
  "event_types": ["payment.batch"]
}
```

Jalankan `internal-apply`. Sambungkan service sendiri seperti di atas atau
jalankan contoh berikut tanpa membangun image baru.

```bash
bash examples/internal/receiver.sh billing "$tenant" 172.30.80.11
go run ./examples/internal/payment payment.batch demo-2
docker logs "$project-billing"
docker logs "$project-orders"
```

Harapkan dua tujuan dan satu applied baru per penerima. Untuk menghentikan
dua contoh ini jalankan `docker stop "$project-orders" "$project-billing"`
lalu `docker stop "$project-orders-db" "$project-billing-db"`.
Untuk pengujian otomatis tanpa konfigurasi pribadi gunakan `make test-internal`.
Tes memakai proyek sementara, port acak dan subnet 172.30.81.0/24.

## Operasi dan batas

- Maksimum 1 MiB, 100 tujuan per tenant dan 50 jenis event unik per
  tujuan. Satu hostname per tenant, IP tetap .10 sampai .254, hanya
  HTTPS port implisit 443. Host harus berupa satu label DNS huruf kecil
  di bawah relay.internal. Gunakan segmen path alfanumerik, _ atau -.
  Query, fragment, wildcard dan port eksplisit ditolak. Semua jawaban
  DNS harus cocok dengan IP yang ditetapkan.
- `internal-apply` membaca daftar lengkap. `[]` menonaktifkan semua
  tujuan. Jeda penerbit dan tunggu antrean kosong sebelum mengubah
  rute. Apply menghentikan API dan worker sebentar. Perubahan jenis
  event atau URL membuat endpoint dan secret baru. Pasang ulang
  direktori secret yang sesuai. Perubahan IP saja mempertahankan
  secret. Endpoint lama dinonaktifkan dan pengiriman tertunda bisa
  dibatalkan. Tidak ada pengiriman retroaktif.
- JSON tidak valid ditolak sebelum layanan dihentikan. Jika apply
  gagal setelah jeda, pulihkan konfigurasi lengkap yang benar dan
  ulangi apply. Jangan menghapus marker applying, folder keys atau
  volume. Periksa tenant, file kunci, CA, konflik subnet dan DNS.
  Readiness tidak membuktikan ketersediaan setiap penerima.
- Gunakan `internal-stop`, `internal-start`, `internal-restart` dan
  `internal-doctor`. Gunakan `internal-setup` lagi hanya saat perlu
  membangun image, misalnya upgrade. Sebelum sertifikat kedaluwarsa,
  siapkan nama baru dengan sertifikat baru dan pindahkan rute setelah
  drain. Untuk pergantian CA gunakan instalasi terpisah dan uji ulang.
- `internal-backup` mengikuti [prosedur lokal](LOCAL.md) untuk database saja.
  Gunakan [backup dan pemulihan lengkap Relay](INTERNAL-RECOVERY.md)
  untuk menyimpan database, konfigurasi, kunci, TLS dan CA bersama.
  Simpan riwayat penerima secara terpisah.
- [ADR-0005](../adr/0005-internal-delivery.md) menjelaskan batas
  isolasi. Tidak ada izin jaringan privat untuk binary produksi.
