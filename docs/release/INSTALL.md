# Relay v0.2.0-rc.2

Panduan ini untuk **dua ZIP standar**. Untuk pengiriman antarservice di
laptop Windows dan backup terjadwal, pilih paket
`relay-v0.2.0-rc.2-laptop-windows-amd64.zip` dan buka
`docs/release/LAPTOP-INSTALL.md` di dalamnya. Jangan menjalankan binary
standar terhadap database profil internal.

Kandidat rilis lokal untuk evaluasi di Windows atau Linux amd64.
Gunakan paket sesuai OS. ZIP memuat tiga binary, kontrak API, contoh
publish dan pemberitahuan lisensi. PostgreSQL, CA sistem dan kredensial
disiapkan terpisah. Go hanya diperlukan untuk menjalankan contoh sumber.

## Periksa dan ekstrak

Gunakan SHA256SUMS dari sumber tepercaya. Checksum mendeteksi perbedaan
byte. Jika arsip dan checksum diganti bersamaan, pemeriksaan ini tidak
membuktikan siapa pembuatnya. Paket lokal ini belum ditandatangani.
Mulai dari direktori tempat ZIP dan SHA256SUMS disimpan.

Windows PowerShell

```powershell
$zip = 'relay-v0.2.0-rc.2-windows-amd64.zip'
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash
if ((Get-Content SHA256SUMS) -notcontains "$hash  $zip") { throw 'Checksum tidak cocok' }
Expand-Archive -LiteralPath $zip -DestinationPath .\relay-rc
Set-Location .\relay-rc
.\bin\relay-admin.exe --version
.\bin\relay-api.exe --version
.\bin\relay-worker.exe --version
```

Linux dengan GNU coreutils dan unzip

```sh
set -eu
zip=relay-v0.2.0-rc.2-linux-amd64.zip
grep -F "  $zip" SHA256SUMS | sha256sum -c -
mkdir relay-rc
unzip -q "$zip" -d relay-rc
cd relay-rc
./bin/relay-admin --version
./bin/relay-api --version
./bin/relay-worker --version
```

Setiap perintah mencetak nama binary dan `v0.2.0-rc.2` tanpa mengakses
database. Gunakan direktori baru untuk setiap ekstraksi.

## Instalasi otomatis dari kode sumber

Untuk memulai dari nol, buka direktori utama checkout v0.2.0-rc.2 yang tepercaya.
Perintah Make memerlukan file dari repositori dan tidak tersedia dalam
ZIP. Ikuti prasyarat di `docs/runbooks/LOCAL.md` pada checkout tersebut.
Di Windows gunakan `mingw32-make` dengan utilitas Git Bash di PATH.

```sh
make setup
make start
make doctor
```

Compose menyiapkan PostgreSQL 18, migrasi, dan API lokal. Worker bawaan
hanya melayani pemeriksaan kesehatan. Jalankan `make tenant` lalu
`make key` di terminal interaktif. Ikuti petunjuk dan simpan token yang
ditampilkan sekali di file privat. Gunakan `examples/publish/README.md`
untuk menguji tenant baru tanpa endpoint.

Gunakan `make stop`, `make start`, dan `make restart` untuk mengelola
layanan. Untuk backup terenkripsi, arahkan `RELAY_BACKUP_CERT` ke
sertifikat publik pemulihan dan `RELAY_BACKUP_DIR` ke direktori privat
yang sudah dibuat. Jalankan `make backup`. Simpan kunci privat pemulihan
dan master key Relay secara aman, terpisah dari arsip. Uji pemulihan
sebelum mengandalkan backup tersebut.

## Uji binary ZIP dengan PostgreSQL 18

Jalankan hanya satu API pada 127.0.0.1 port 8080. Jika menggunakan
Compose pada port yang sama, hentikan dulu layanan tersebut.

Untuk memakai binary secara langsung dengan database uji yang telah
dimigrasi dan diberi grants Relay, siapkan file DSN privat per role
di luar direktori paket. Gunakan URL PostgreSQL satu baris per file.
Gunakan master key base64 32 byte dan ID yang sesuai dengan database.
Contoh Linux berikut mengasumsikan file telah dibuat oleh operator.

```sh
export RELAY_ENV=local
export DATABASE_URL_FILE="$HOME/.relay-test/api.dsn"
export RELAY_MASTER_KEY_B64_FILE="$HOME/.relay-test/master"
export RELAY_MASTER_KEY_ID=local-1
./bin/relay-api
```

Di terminal lain, jalankan `./bin/relay-api readycheck`. Gunakan
`DATABASE_URL_FILE` untuk role admin saat menjalankan
`./bin/relay-admin tenant create demo` dan
`./bin/relay-admin key create TENANT_UUID` di terminal interaktif.
Simpan hanya token dalam file privat. Ikuti `examples/publish/README.md`
untuk menguji dua POST identik tanpa endpoint tujuan. Cabut key dengan
`./bin/relay-admin key revoke TENANT_UUID KEY_UUID`. Hentikan API dengan
Ctrl+C. Jangan menjalankan dispatch atau migrasi pada database pelanggan.

## Batas rilis

Rilis ini mempertahankan schema versi 4 dan kontrak API v1. Simpan
binary sebelumnya, backup yang sudah diuji dan master key yang cocok.
Saat upgrade, hentikan penerimaan dan dispatch, tunggu drain, lalu
verifikasi versi, readiness dan satu event uji sebelum melanjutkan.
Untuk rollback gunakan binary lama yang kompatibel dengan schema.
Jangan menurunkan versi schema secara destruktif. Pengiriman dapat
berulang dan penerima perlu melakukan deduplikasi berdasarkan ID event.
Persyaratan jaringan, backup di luar host dan kapasitas HTTPS pada
lingkungan tujuan masih harus dibuktikan sebelum menerima trafik nyata.
