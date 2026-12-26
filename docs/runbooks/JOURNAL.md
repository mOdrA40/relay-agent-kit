# Jurnal Git dan salinan offline

## Integrasi pertama

Gunakan checkout Relay tepercaya, profil internal yang berjalan, cabang
lokal `dev` dan registry kosong. Di Windows, jalankan sekali dari root
checkout dengan akun pemilik. Perintah ini membuat tenant dan kunci baru,
sertifikat 90 hari, satu rute dan satu container penerima. API dan worker
berhenti sebentar ketika daftar rute diterapkan. Jangan jalankan kembali
jika jurnal sudah terpasang.

```powershell
.\relay.ps1 internal-journal-init
.\relay.ps1 internal-status
```

Jurnal mencatat ujung cabang saat aktivasi, lalu mengikuti riwayat
first-parent cabang dev. Setiap siklus watchdog memproses maksimal 20
commit, selama Docker aktif dan instalasi tidak dijeda. Backup tertunda
didahulukan. Tidak ada hook, fetch, push, atau perubahan ke repo lain.
Commit pada cabang lain tidak dicatat satu per satu ketika digabung lewat
merge commit. Penulisan ulang riwayat yang membuang posisi terakhir
menghentikan sinkronisasi. Periksa riwayat sebelum mengganti posisi.

Event `git.commit` berisi nama proyek `relay-agent-kit` dan hash commit.
Relay menambah waktu event dan ID webhook. Jurnal memverifikasi HTTPS
melalui pemeriksaan kesiapan, memvalidasi tanda tangan dan menyimpan satu
berkas per hash di `.relay-internal/journal/entries`. Jaga seluruh state
tetap privat. Penerima tidak mendapat token penerbit, CA privat, akses repo
atau akses ke socket Docker. Masa berlaku sertifikat mengikuti panduan
[internal](INTERNAL.md). Pertahankan rute journal dan alamat .20 saat
menambah penerima lain. Gunakan satu penulis jurnal.

Untuk mengejar commit tanpa menunggu jadwal dan memeriksa posisi terakhir,
gunakan perintah berikut. Jika respons penerima hilang, pengulangan memakai
kunci idempotensi yang sama. Periksa pengiriman dead sebelum melakukan replay.

```powershell
.\relay.ps1 internal-journal-sync
Get-Content .relay-internal\journal\cursor
git rev-parse refs/heads/dev
```

## Ekspor terpisah dari jadwal

Backup terjadwal tetap pada pukul 03.00. Backup penuh menghentikan
pengiriman dan jurnal sementara. Format internal-v2 menyertakan token
penerbit jurnal, posisi terakhir dan tanda terima di dalam state.cms.
Penerima bisnis lain tetap harus memiliki backup sendiri. Relay juga tidak
menyimpan isi repo Git, simpan checkout dan riwayat Git secara terpisah.

Pilih USB fisik non-sistem dengan ruang cukup. Ganti E dengan huruf drive
yang sudah diperiksa. Perintah pertama hanya diperlukan bila backup belum
memuat perubahan terbaru. Perintah kedua menolak arsip lebih tua dari 36
jam, memeriksa digest dan kedua bagian CMS, lalu memverifikasi salinannya
sebelum memberi nama akhir. Tidak ada penimpaan atau penyalinan kunci.

```powershell
.\relay.ps1 internal-scheduled-backup
.\deploy\laptop\offline.ps1 -Drive E
```

Catat nama arsip dan SHA-256 yang dicetak di tempat tepercaya terpisah.
Simpan kunci pemulihan pada media privat terpisah sesuai [panduan
laptop](LAPTOP.md). Siapa pun yang memiliki arsip dan kunci bisa membaca
seluruh state. Gunakan fitur eject Windows, lalu cabut USB. Salinan di
SSD internal atau USB yang tetap terhubung belum offline.

Untuk memeriksa ulang setelah memasang media, isi variabel dari inventaris
tepercaya dan lokasi kunci privat terpisah. Verifikasi tidak memerlukan
Docker maupun instalasi Relay aktif.

```powershell
.\deploy\laptop\offline.ps1 -Drive E -Verify -Name $namaArsip -SHA256 $digest -RecoveryKey $kunciPrivat
```

Ikuti [pemulihan ke instalasi baru](INTERNAL-RECOVERY.md) menggunakan
versi source yang mendukung jurnal. Pastikan sumber lama berhenti.
Pulihkan riwayat Git dan periksa posisi jurnal. Restore tidak mengaktifkan
watchdog atau sinkronisasi Git. Setelah verifikasi, jalankan
`internal-start` dan `internal-journal-sync`. Untuk melanjutkan sinkronisasi
otomatis pada instalasi baru, buat penanda dengan
`New-Item -ItemType File .relay-internal\journal-enabled` lalu aktifkan
otomatisasi laptop sesuai panduan. Jangan membuat tenant jurnal kedua.
