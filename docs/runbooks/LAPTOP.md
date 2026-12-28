# Operasi Relay pada satu laptop Windows

Targetnya profil internal lokal, Docker Desktop Linux dengan konteks
`desktop-linux`, Windows PowerShell, Git for Windows dan checkout tepercaya.
API hanya mendengarkan di loopback host. Profil standar M13 dan pengiriman
publik tidak berubah. Jangan menghubungkan data pelanggan ke contoh ini.

## Aktivasi

Selesaikan [setup internal](INTERNAL.md) dahulu. Dari root checkout gunakan
PowerShell akun pemilik, tanpa elevasi. Hentikan penerbit sebelum upgrade.
Simpan salinan state dan database yang konsisten sebelum mengganti image.

```powershell
.\relay.ps1 internal-enable
go build -trimpath -ldflags=-H=windowsgui -o bin/relay-laptop.exe ./tools/laptop
.\deploy\laptop\tasks.ps1 install
.\relay.ps1 internal-status
```

Enable membangun image dari checkout dan menjalankan stack dengan volume
terikat identitas. Perintah ini tidak memigrasikan schema. Gunakan
`internal-setup` untuk migrasi terencana. Registrasi terpisah membuat dua
tugas per proyek. Tugas bergantung pada lokasi checkout dan menjalankan
kode lokal sebagai pemilik. Batasi izin tulis checkout, periksa perubahan
sebelum berganti branch, dan lepas tugas sebelum memindahkan folder.

- Watchdog berjalan setiap lima menit dalam sesi aktif. Kedua tugas
  memakai peluncur Go tanpa jendela terminal di bin/relay-laptop.exe.
  Pertahankan berkas tersebut selama penjadwalan aktif. Tugas tersimpan
  dalam folder Task Scheduler khusus proyek di bawah Relay-PROJECT.
  Buka Docker Desktop sendiri. Saat Docker ditutup atau mesin Linux belum
  siap, Relay melewati pemeriksaan tanpa membuka Docker.
  Ia memeriksa penguncian instalasi, konfigurasi, CA, volume, PostgreSQL,
  dan kunci rute sebelum memastikan API dan worker berjalan. Proses
  yang keluar dapat dijalankan lagi pada siklus berikutnya. Kegagalan
  readiness dilaporkan. Layanan yang masih hidup tidak dimatikan paksa.
- Backup penuh dijadwalkan pukul 03.00 lokal dengan StartWhenAvailable.
  Jika Docker belum aktif, penanda backup-due menyimpan satu permintaan.
  Setelah Docker aktif dan layanan pulih, watchdog membandingkan waktu
  di `last-backup` dengan pukul 03.00 terakhir. Jika Windows melewatkan
  seluruh pemicu, satu backup mengejar semua hari tertunda sekalipun
  `backup-due` tidak ada. Instalasi tanpa riwayat dan tanpa permintaan
  menunggu pukul 03.00 pertama sejak aktivasi. Stop manual tetap dihormati.
  Backup yang selesai sejak pukul 03.00 memenuhi jadwal tersebut, termasuk
  saat tugas Windows datang terlambat. Observer memeriksa hash arsip
  secara terpisah. Bila catatan rusak atau waktunya di masa depan,
  periksa jam lokal, arsip dan SHA-256 sebelum meminta backup manual.
- Watchdog dan tugas Backup berbagi kunci eksklusif Windows. Berkas kosong
  `backup-scheduler.lock` tetap ada setelah selesai dan tidak perlu dihapus.
  Jika tugas lain memegang kunci, tunggu hingga selesai. Perintah PowerShell
  `./relay.ps1 internal-scheduled-backup` tanpa `-ExpectedProject`
  meminta backup tambahan meski jadwal sudah terpenuhi. Jika Docker
  tertutup, permintaan ini menunggu sampai Docker dinyalakan manual.
  Backup menghentikan API, worker dan jurnal sebentar. Jika `paused`
  tertinggal setelah kegagalan, periksa kondisi instalasi sebelum melanjutkan.
  Task Scheduler dapat mengulang kegagalan dua kali dengan interval
  15 menit. API dan worker berhenti sementara selama backup M16.
  Kedua tugas mendapat batas enam jam karena watchdog juga menjalankan
  backup tertunda. Jalankan ulang `deploy\laptop\tasks.ps1 install`
  untuk memperbarui batas lama 15 menit pada watchdog milik proyek ini.
  Saat Docker aktif, status dan backup memvalidasi kecocokan sertifikat
  dengan kunci pemulihan. Bila berbeda, cari kembali pasangan asli.
  Jangan menimpa kunci atau menghapus arsip lama.
  Keduanya dilanjutkan setelah arsip dan kunci lolos pemeriksaan.
  Bila gagal setelah jeda, otomatisasi tetap berhenti. Selidiki penyebab
  dan verifikasi kunci sebelum `internal-start`. Perintah ini juga
  diperlukan setelah `internal-backup-full` manual.
- CPU dibatasi masing-masing 0,5 untuk API dan worker, 1 untuk PostgreSQL.
  Batas RAM masing-masing 256 MiB, 256 MiB dan 768 MiB. Batas proses
  masing-masing 128, 128 dan 256. Log lokal maksimal tiga berkas
  10 MiB per layanan. Ini batas awal untuk laptop 2 CPU Docker.
  Ukur ulang beban sebelum menentukan kapasitas. Penerima dan aplikasi
  lain memiliki siklus hidup sendiri.
- Tidak ada jaminan operasi ketika logout, sleep, mati atau storage rusak.
  Jangan gunakan kebijakan restart Docker yang melewati pemeriksaan
  jeda, kunci dan volume. Jangan menonaktifkan fsync atau synchronous_commit.

## Pemeriksaan dan kendali

```powershell
.\relay.ps1 internal-status
.\deploy\laptop\tasks.ps1 status
.\relay.ps1 internal-stop
.\relay.ps1 internal-start
```

Status menunjukkan waktu tugas, hasil terakhir, kesehatan layanan, kapasitas
filesystem PostgreSQL serta umur backup. Hasil 0 menandakan perintah selesai.
Periksa juga status jeda dan waktu arsip. Sebelum backup pertama, status
menampilkan pending. Umur di atas 36 jam atau digest yang berubah menghasilkan
kegagalan. Status memeriksa digest arsip terbaru, sehingga durasi mengikuti
ukuran arsip. Pantau juga ruang disk fisik Windows dan folder arsip. Tidak
ada penghapusan otomatis, pengiriman alert eksternal atau janji kapasitas.

`internal-stop` menjeda kedua tugas secara logis sampai start eksplisit.
Jangan hanya menghentikan container dari Docker Desktop jika ingin berhenti
permanen. Jika lock tertinggal setelah listrik padam, pastikan tidak ada
operasi aktif dan periksa marker applying/restoring serta integritas backup.
Jangan memaksa start atau menghapus marker untuk melewati pemeriksaan.
Gunakan checkout baru untuk restore parsial.

Untuk melepas otomatisasi tanpa menghapus data atau mematikan layanan:

```powershell
.\deploy\laptop\tasks.ps1 remove
.\relay.ps1 internal-disable
```

## Kunci dan pemulihan

PowerShell membuat direktori privat khusus akun pada enable pertama.
PROJECT adalah COMPOSE_PROJECT_NAME di compose.env. Jangan menyalin isi
compose.env ke terminal atau tiket dukungan.

- Arsip berada di `%LOCALAPPDATA%\Relay-Archives-PROJECT`.
- Sertifikat dan kunci RSA PEM berada di `%USERPROFILE%\.relay-recovery-PROJECT`.
  Kunci privat dibatasi ACL dan tidak memiliki frasa sandi. Lindungi
  disk Windows dan simpan salinan kunci pada media offline terpisah.
  Sertifikat awal berlaku 365 hari. Rencanakan penggantian sebelum habis
  dan pertahankan kunci lama untuk arsip lama.
- Jalankan `.\relay.ps1 internal-scheduled-backup` untuk backup segera
  dengan jeda layanan. Simpan kuitansi SHA-256 di inventaris independen
  dan salin arsip ke media lain. Arsip dan kunci pada laptop yang sama
  tidak dapat diandalkan untuk kehilangan seluruh perangkat.
- Ikuti [pemulihan M16](INTERNAL-RECOVERY.md) ke checkout baru. Cadangkan
  data [penerima](RECEIVER.md) secara terpisah. Aktivasi tugas tidak
  dipulihkan dari arsip. Isolasi instalasi lama dan rekonsiliasi data
  sebelum mengaktifkan proyek pengganti.

Setelah reboot Windows yang direncanakan operator, login, tunggu Docker
siap dan periksa waktu terakhir Watchdog, status, tenant, volume dan
pengiriman sintetis. Uji container terisolasi tidak membuktikan pemulihan
setelah reboot fisik.

## Beban lokal

Mulai dari 5 event per detik untuk dua penerima yang cepat. Pantau umur
antrean dan percobaan ulang sebelum menaikkan beban. Dalam [uji M18](../release/laptop-capacity.md),
p95 pengiriman normal naik dari 56 ms ke 15 detik saat satu penerima menunda
respons tiga detik. Jika antrean terus bertambah, kurangi laju penerbit
dan periksa penerima. Simpan event dan kunci deduplikasi secara permanen
sebelum mengirim respons sukses. Pindahkan pekerjaan berat ke proses
terpisah. Batas CPU dan RAM M17 tetap berlaku.

M19 memakai **satu** worker dengan 32 slot. Satu endpoint dapat memakai
maksimal 28 slot. Jangan menambah replika worker. Dua endpoint lambat
masih bisa memenuhi seluruh slot. Antrean ke endpoint lambat itu sendiri
tetap bisa panjang. Periksa [hasil audit M19](../release/laptop-audit.md)
sebelum memakai profil ini untuk pekerjaan yang peka terhadap latensi.
