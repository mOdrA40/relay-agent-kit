# Panduan instalasi lokal Relay

Gunakan checkout tepercaya v0.2.0-rc.2 pada satu mesin dengan Docker Linux.
Panduan ini untuk pengembangan dan evaluasi. API hanya dibuka di
loopback. Worker lokal hanya melayani probe kesehatan. Untuk menguji
pengiriman HTTPS terisolasi gunakan `make staging`. Baca [persyaratan
produksi](PRODUCTION.md) sebelum mempertimbangkan trafik pelanggan.

## Persiapan

Gunakan Docker dengan Compose modern, Bash, GNU Make, OpenSSL 3 dan
GNU coreutils. Pastikan Docker context mengarah ke daemon lokal yang
Anda kendalikan. Build pertama dapat mengunduh image dan modul yang
dipatok. Go di host hanya diperlukan untuk contoh Go dan build paket.
Di Windows gunakan Docker Desktop dengan Linux containers, Windows
PowerShell 5.1 dan Git for Windows. Launcher PowerShell memilih Git
Bash dari lokasi git.exe. Perintah pengelolaan lokal bisa dijalankan
tanpa Make dengan mengganti `make` menjadi `.\relay.ps1`. Untuk memakai
`mingw32-make` langsung, letakkan utilitas Git Bash sebelum WSL di PATH.

```powershell
.\relay.ps1 setup
.\relay.ps1 doctor
```

Di Linux dari root checkout

```sh
make setup
make doctor
```

`setup` membuat kredensial acak, membangun image, memulai PostgreSQL,
menerapkan migrasi dan grants lokal, lalu menunggu API dan worker.
Alamat default adalah http://127.0.0.1:8080. Jika port sudah dipakai,
pilih port sebelum setup pertama, misalnya `RELAY_SETUP_PORT=8181 make setup`
di Bash atau `$env:RELAY_SETUP_PORT='8181'` di PowerShell. Nilai 0
memilih port sementara yang bisa berubah setiap restart. Contoh publish
bawaan hanya memakai 8080. Gunakan port dari keluaran doctor.

## Mengelola layanan

| Perintah | Efek |
|---|---|
| `make setup` | Membangun dan menjalankan layanan. Pengulangan memakai identitas dan volume yang sama. |
| `make start` | Menyalakan kembali layanan dari image versi checkout, termasuk migrasi yang belum diterapkan. |
| `make stop` | Menghentikan container tanpa menghapus data. |
| `make restart` | Stop lalu start dan pemeriksaan otomatis. |
| `make doctor` | Memeriksa kecocokan konfigurasi, volume, PostgreSQL, readiness dan metrik API, kesehatan worker, versi dan port. |
| `make tenant` | Meminta nama dan membuat tenant baru. Simpan UUID yang dikembalikan. |
| `make key` | Meminta UUID tenant pada terminal interaktif dan menampilkan UUID key beserta token sekali. |
| `make revoke` | Meminta UUID tenant dan UUID key untuk mencabut key tersebut. |
| `make backup` | Membuat satu arsip terenkripsi saat PostgreSQL aktif. |

Gunakan tenant sintetis baru tanpa endpoint untuk [contoh dua kali
publish](../../examples/publish/README.md). Simpan hanya token dalam file
privat di luar repositori. Jangan menaruhnya di argumen, riwayat shell,
log atau tiket. Cabut key uji setelah selesai. Bila terminal Git Bash
tidak terdeteksi sebagai TTY, gunakan terminal PowerShell interaktif.
Jangan mengalihkan output pembuatan key ke berkas.

## Menjaga data dan mendiagnosis kegagalan

- Instalasi ini terpisah dari Compose manual. File `.env` lama tidak
  diimpor. Jangan menjalankan perintah Compose manual untuk mengelola
  instalasi ini. Gunakan satu checkout per instalasi, pada disk privat.
- Simpan salinan terenkripsi `.relay-local/compose.env` di lokasi terpisah.
  File ini berisi password, master key, identitas proyek dan port. Linux
  membutuhkan mode 0700 pada direktori dan 0600 pada file. Windows
  membatasi ACL instalasi ke akun pembuat. Pengguna dengan akses daemon
  Docker tetap dapat membaca konfigurasi container. Jangan mencetak
  hasil `docker inspect` atau konfigurasi Compose lengkap ke log.
- Sidik jari file harus cocok dengan label volume PostgreSQL eksternal
  yang dibuat saat instalasi. Jika tidak cocok, periksa Docker context,
  lokasi checkout, izin dan salinan asli file sebelum mencoba lagi.
  Jangan menyunting file, mengganti nama volume atau menghapus state.
  Jika seluruh direktori hilang, pulihkan dahulu. Setup pada checkout
  tanpa state akan membuat proyek baru dan tidak mencari data lama.
- Bila setup terhenti setelah volume tersedia, ulangi setup setelah
  penyebabnya diperbaiki. Jika pembuatan state pertama terputus sebelum
  volume dibuat, pastikan belum ada database terkait sebelum memakai
  checkout baru. Periksa proses yang masih aktif sebelum membersihkan
  direktori lock kosong yang tertinggal akibat crash.
- Bila doctor gagal, periksa Docker, ruang disk, port dan hasil migrasi.
  Kegagalan setelah stop memang diharapkan. Jalankan start untuk
  menyalakan kembali. Jangan menghapus volume untuk memperbaiki startup.

## Backup dan pemulihan

Siapkan sertifikat publik RSA khusus pemulihan dan direktori privat
di luar checkout yang mendukung hard link. Simpan private key di tempat
terpisah. Pastikan sertifikat sesuai catatan operator. Contoh dari Bash

```sh
export RELAY_BACKUP_CERT="$HOME/relay-recovery/recipient.crt"
export RELAY_BACKUP_DIR="$HOME/relay-archives"
make backup
```

PowerShell menerima path Windows melalui variabel lingkungan yang sama.
Di Windows gunakan path absolut Windows untuk sertifikat dan direktori.
Backup lokal menggunakan socket PostgreSQL di container sebagai postgres.
Hanya sertifikat publik yang diteruskan. Sediakan ruang sementara bagi
arsip di container dan tujuan. File .cms, kuitansi .sha256 dan metrik
relay_backup.prom disimpan di tujuan. Simpan kuitansi yang dicetak dalam
inventaris tepercaya terpisah. Salin arsip ke perangkat lain. Kuitansi
di direktori yang sama saja tidak membuktikan asal arsip.

Untuk menjalankan otomatis, gunakan scheduler lokal dengan akun yang
sama dan direktori kerja checkout. Contoh crontab Linux menggunakan
path contoh yang harus disesuaikan dan lingkungan Docker yang tersedia

```cron
15 2 * * * cd /srv/relay && RELAY_BACKUP_CERT=/secure/recipient.crt RELAY_BACKUP_DIR=/archives /usr/bin/make backup
```

Setup tidak memasang scheduler atau menghapus backup lama. Pantau
exit status dan umur backup. Jangan mengandalkan salinan di laptop
untuk kehilangan seluruh laptop. Ikuti [prosedur pemulihan](RECOVERY.md)
ke cluster kosong memakai checksum independen, kunci pemulihan dan
master key yang sesuai. Pulihkan role dan grants sesuai sumber lokal
termasuk relay_worker NOLOGIN. Jangan restore ke volume aktif atau
mengaktifkan dispatch saat merekonsiliasi data setelah snapshot.

## Upgrade dan rollback

1. Catat versi, commit, image lokal dan schema. Hentikan penulisan klien,
   buat backup, pastikan dapat dipulihkan dan amankan konfigurasi.
2. Jalankan `make stop`. Pertahankan state dan image lama. Tinjau migrasi
   versi tujuan sebelum memperbarui checkout yang sama. v0.2.0-rc.2 tetap memakai
   schema 4. Instalasi manual RC.1 tidak otomatis diadopsi.
3. Jalankan `make setup`, `make doctor` dan publish sintetis sebelum
   melanjutkan penggunaan.
4. Untuk rollback, hentikan versi baru lalu gunakan kembali checkout
   terverifikasi yang mendukung state ini dan schema saat ini. Jalankan
   start jika image lama tersedia. Jika schema tidak kompatibel, lakukan
   perbaikan maju atau pemulihan terisolasi. Jangan menjalankan migrasi
   turun yang merusak data.
