# Relay v0.2.0-rc.2 di laptop Windows

Paket `relay-v0.2.0-rc.2-laptop-windows-amd64.zip` menyiapkan API,
PostgreSQL, satu worker pengiriman HTTPS internal dan peluncur tugas Windows.
Gunakan untuk layanan lokal pada laptop tepercaya. Docker Desktop dibuka
manual. Tidak ada VPS, akun cloud atau port publik yang perlu disiapkan.

**Sudah memakai RC1 atau jurnal Git?** Jalankan `.\relay.ps1 internal-status`
dari folder instalasi lama. Lewati instalasi baru dan baca bagian
[upgrade dan rollback](#upgrade-dan-rollback). Jangan mengekstrak ZIP
ke folder aktif, mendaftarkan tugas kedua, atau membuat ulang jurnal.

## 1. Periksa paket sebelum menjalankan skrip

Gunakan Windows PowerShell 5.1 sebagai pengguna pemilik instalasi tanpa
elevasi. Siapkan Git for Windows dengan Bash dan OpenSSL 3, serta Docker
Desktop dengan Linux containers dan Compose v2. Peluncur Windows sudah
tersedia di `bin\relay-laptop.exe`. Instalasi dari paket tidak memerlukan
Go atau Make di Windows. Build pertama di Docker dapat mengunduh image
dan dependensi. Sediakan ruang untuk image, volume database dan arsip.

Dari folder berisi ZIP dan `SHA256SUMS` yang tepercaya, periksa checksum
dan ekstrak ke folder baru di disk lokal NTFS. Gunakan lokasi tetap yang
hanya bisa ditulis pemilik. Paket lokal ini belum ditandatangani. Jika
arsip dan checksum sama-sama diganti, kecocokan hash tidak menjamin asalnya.

```powershell
$ErrorActionPreference = 'Stop'
$zip = 'relay-v0.2.0-rc.2-laptop-windows-amd64.zip'
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash
if ((Get-Content -LiteralPath .\SHA256SUMS) -notcontains "$hash  $zip") {
    throw 'Checksum paket tidak cocok'
}
$folder = Join-Path $env:LOCALAPPDATA 'Relay-v0.2.0-rc.2'
if (Test-Path -LiteralPath $folder) { throw 'Folder tujuan sudah ada' }
Expand-Archive -LiteralPath $zip -DestinationPath $folder
Set-Location -LiteralPath $folder
Get-Item .\relay.ps1, .\bin\relay-laptop.exe
Get-Content .\internal\version\VERSION
```

Pastikan versi yang tercetak `v0.2.0-rc.2`. Semua perintah selanjutnya
dijalankan dari folder yang memuat `relay.ps1`. ZIP standar tiga binary
memiliki prosedur [instalasi tersendiri](INSTALL.md).

## 2. Nyalakan Docker dan pasang layanan

Buka Docker Desktop sendiri dan tunggu sampai engine siap. Pastikan
konteks aktif `desktop-linux`, jenis engine `linux`, dan Compose tersedia.
Hentikan proses jika salah satu pemeriksaan gagal.

```powershell
git --version
docker context show
docker info --format '{{.OSType}}'
docker compose version
```

Default API memakai `127.0.0.1:8181` dan jaringan penerima memakai
`172.30.80.0/24`. Jika bentrok dengan aplikasi atau VPN, pilih port dan
subnet bebas **sebelum setup pertama** dengan `$env:RELAY_SETUP_PORT` dan
`$env:RELAY_SETUP_OCTET`. Contoh nilai `'8182'` dan `'87'` menggunakan
port 8182 dan subnet `172.30.87.0/24`. Jangan mengedit `compose.env`.

```powershell
.\relay.ps1 internal-setup
if ($LASTEXITCODE -ne 0) { throw 'Setup gagal' }
.\relay.ps1 internal-doctor
if ($LASTEXITCODE -ne 0) { throw 'Layanan belum siap' }
.\relay.ps1 internal-list
```

Setup membuat `.relay-internal`, volume PostgreSQL khusus proyek, CA lokal
dan registry kosong. Cari versi RC2, alamat loopback dan pesan
`Internal worker ready`. Daftar kosong pada instalasi baru wajar.
Pengiriman pertama memerlukan tenant, penerima dan rute sesuai
[panduan internal](../runbooks/INTERNAL.md). Uji dengan data sintetis.

**Jurnal Git opsional.** Paket tidak memuat riwayat Git. Jika jurnal
dibutuhkan, gunakan sejak awal checkout Relay tepercaya dengan cabang
lokal `dev`, ikuti [panduan jurnal](../runbooks/JOURNAL.md) dan bangun
peluncur sesuai [panduan laptop](../runbooks/LAPTOP.md). Jangan menjalankan
`internal-journal-init` dalam folder ZIP atau membuat repositori kosong
untuk mengganti riwayat asli.

## 3. Aktifkan pemulihan dan buat backup pertama

Pastikan Docker masih berjalan. Lakukan saat tidak ada penerbit aktif.
Backup menghentikan API dan worker sebentar, termasuk jurnal bila terpasang.

```powershell
.\relay.ps1 internal-enable
if ($LASTEXITCODE -ne 0) { throw 'Aktivasi gagal' }
.\deploy\laptop\tasks.ps1 install
.\relay.ps1 internal-scheduled-backup
if ($LASTEXITCODE -ne 0) { throw 'Backup gagal' }
.\relay.ps1 internal-status
if ($LASTEXITCODE -ne 0) { throw 'Pemeriksaan instalasi gagal' }
```

Periksa dua tugas aktif, pesan `Automation enabled`, API, worker dan
PostgreSQL sehat, `fsync=on`, `sync_commit=on` serta umur backup terbaru.
Status pending atau deferred berarti backup pertama belum terverifikasi.
Tugas yang baru didaftarkan bisa menampilkan `not run yet`. Periksa
`.\deploy\laptop\tasks.ps1 status` setelah siklus pertama.

- Watchdog memeriksa layanan setiap lima menit selama akun pemilik login.
  Peluncur bekerja tanpa jendela terminal dan tidak membuka Docker Desktop.
- Backup harian dijadwalkan pukul 03.00 waktu laptop. Bila Docker tutup,
  watchdog menjalankan backup tertunda setelah layanan pulih. Selama
  laptop mati, tidur atau pengguna logout, layanan bisa tidak tersedia.
- Arsip berada di `%LOCALAPPDATA%\Relay-Archives-PROJECT` dan kunci di
  `%USERPROFILE%\.relay-recovery-PROJECT`. PROJECT adalah identitas pada
  nama tugas. Simpan salinan kunci terpisah dari arsip. Catat SHA-256
  secara independen. Dua disk dalam laptop tetap berisiko hilang bersamaan.
  Saat USB tersedia, ikuti [ekspor dan verifikasi](../runbooks/JOURNAL.md).

## 4. Operasi dan diagnosis

| Situasi | Tindakan |
|---|---|
| Ingin berhenti sampai dinyalakan manual | Jalankan `.\relay.ps1 internal-stop`. Lanjutkan dengan `.\relay.ps1 internal-start`, lalu `.\relay.ps1 internal-status`. |
| Docker tertutup | Buka manual dan tunggu siklus watchdog. Periksa status saat engine aktif agar kesehatan dan umur backup benar-benar diperiksa. |
| Backup lebih tua dari 36 jam atau digest berbeda | Periksa ruang disk, jadwal dan arsip asli. Pertahankan salinan yang ada. Jangan menimpa kunci. |
| Instalasi terkunci atau backup gagal setelah jeda | Pastikan tidak ada tugas yang sedang berjalan. Periksa penyebab dan integritas arsip sebelum start. Jangan menghapus penanda lock, applying atau restoring untuk memaksa layanan hidup. |
| Volume hilang atau identitas tidak cocok | Periksa konteks Docker dan instalasi asal. Jangan membuat volume kosong, menjalankan prune atau menghapus data. |

## Upgrade dan rollback

Pembuatan paket RC2 tidak memperbarui instalasi aktif. Sebelum pergantian
versi, hentikan penerbit, selesaikan pengiriman aktif, buat backup baru
dan catat versi, revisi sumber, image, digest dan lokasi kunci. Uji restore
terisolasi dahulu. Simpan instalasi, image lama dan riwayat Git asli.
Jangan memindahkan folder selama tugas masih menunjuk ke lokasi tersebut.

Untuk upgrade terencana di checkout yang sama, jalankan `internal-stop`
setelah backup berhasil. Gunakan sumber RC2 tepercaya, pertahankan
`.relay-internal` dan volume lama, lalu jalankan `internal-setup` dalam
jendela perawatan. Setup akan menjalankan migrasi dan menyalakan layanan.
Verifikasi versi RC2 dengan `internal-doctor`, periksa `internal-status`
dan uji satu pengiriman sintetis sebelum membuka penerbit. Setelah itu,
buat backup RC2. Jangan memakai `internal-enable` untuk mengganti versi
atau menginisialisasi ulang jurnal. Bila RC1 tetap dipakai, simpan checkout
aslinya untuk pemulihan.

**Pulihkan dengan revisi pembuat backup.** Pemeriksaan restore membandingkan
versi arsip dengan versi aplikasi. Gunakan checkout RC1 yang sesuai untuk
arsip RC1, termasuk dukungan jurnal jika diperlukan. Untuk RC2 gunakan
revisi RC2 yang sama. Jangan mengubah metadata arsip. Ikuti
[prosedur pemulihan](../runbooks/INTERNAL-RECOVERY.md) di folder baru
tanpa `.relay-internal`, dengan instalasi lama terisolasi. Pulihkan riwayat
deduplikasi milik penerima lain secara terpisah.

Jika kandidat gagal sebelum menerima trafik, hentikan kandidat dan
pastikan tugas kandidat tidak bisa menghidupkannya kembali. Dari instalasi
lama yang tetap utuh, jalankan `internal-start` dan `internal-doctor`.
Jika sudah ada penulisan baru, rekonsiliasi event dan pengiriman dahulu
agar rollback tidak menghilangkan data atau mengulang efek bisnis.
Jangan menjalankan dua dispatcher untuk antrean yang sama.
