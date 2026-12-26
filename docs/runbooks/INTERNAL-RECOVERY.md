# Pemulihan lengkap Relay internal

Gunakan hanya pada profil internal Docker untuk data sintetis. Prosedur
ini membutuhkan checkout tepercaya dari revisi yang sama, GNU tar, GNU
coreutils, OpenSSL 3 dengan CMS AES-256-GCM, Compose dan disk privat.
Perintah Bash berikut juga tersedia melalui `.\relay.ps1` di PowerShell.
Di Windows, gunakan jalur absolut Windows untuk variabel berisi nama file.
Jika memperbarui instalasi M14, tinjau dahulu konfigurasi dan simpan
salinan aman instalasi lama. Bangun ulang image via `internal-setup`
dalam jendela perawatan agar perintah verifikasi tersedia.

## Buat titik pemulihan

1. Siapkan sertifikat publik RSA tepercaya khusus backup. Simpan kunci
   privat di tempat terpisah. Batasi direktori tujuan di luar checkout
   untuk operator. Pastikan filesystem mendukung hard link dan tersedia
   ruang untuk dump terenkripsi serta salinan bundel.
2. Hentikan penerbit dan penulisan manual. Biarkan PostgreSQL aktif.
   Selesaikan `internal-apply` jika ada perubahan. Jangan menyunting
   file privat atau menjalankan Compose langsung selama operasi.
3. Jalankan perintah berikut. API dan worker akan berhenti. Kegagalan
   setelah jeda juga dapat meninggalkan keduanya berhenti.

```bash
export RELAY_BACKUP_DIR="$HOME/relay-archives"
export RELAY_BACKUP_CERT="$HOME/recovery/recipient.crt"
make internal-backup-full
```

Bundel tar memiliki dua anggota terenkripsi CMS, `db.cms` dan
`state.cms`. State memuat identitas dan kredensial Compose, master key,
konfigurasi aktif, daftar rute, seluruh kunci endpoint, TLS dan CA privat.
Folder kandidat dibangun lagi dari konfigurasi pada apply berikutnya.
Token milik penerbit, volume aplikasi penerima dan `.relay-receivers/`
dikelola pemilik layanan masing-masing. Cadangkan secara terpisah.
Pengecualian khusus [jurnal Git bawaan](JOURNAL.md) memakai format
internal-v2 yang menyimpan token dan tanda terima jurnal di state.cms.
Pembaca M20 juga menerima format internal-v1 tanpa jurnal.
Perintah ini tidak memperbarui metrik backup DB biasa.

4. Simpan SHA-256 yang dicetak, nama arsip, revisi source, waktu, versi
   dan identitas operator dalam inventaris tepercaya di luar host.
   Salin bundel ke media independen, cocokkan digest dan uji pemulihan.
   File .sha256 di samping bundel tidak membuktikan asalnya. Siapa pun
   dengan sertifikat publik dapat membuat bundel lain. Jangan memulihkan
   arsip tanpa catatan digest dari pembuat backup tepercaya.
5. Untuk backup rutin, setelah aman jalankan `make internal-start`
   dan `make internal-doctor` pada sumber, lalu buka penerbit.
   Untuk perpindahan, pertahankan sumber dalam keadaan terisolasi.

## Pulihkan ke instalasi baru

Pastikan sumber lama tidak dapat menerima event atau mengirim webhook,
termasuk setelah reboot. Gunakan host terpisah atau bebaskan jaringan
Docker dan port yang bentrok tanpa menghapus volume lama. Gunakan checkout
baru tanpa `.relay-internal`. Sediakan kunci PEM melalui file privat yang
dapat dibaca secara noninteraktif dan ruang untuk dua salinan bundel
serta database hasil pemulihan.

```bash
export RELAY_RECOVERY_ARCHIVE="$HOME/relay-archives/NAMA_ARSIP.tar"
export RELAY_RECOVERY_SHA256="DIGEST_DARI_INVENTARIS_TEPERCAYA"
export RELAY_RECOVERY_KEY="$HOME/recovery/recipient.key"
make internal-restore
unset RELAY_RECOVERY_KEY
make internal-list
```

Perintah memeriksa digest salinan privat dan autentikasi kedua anggota
sebelum menggunakan isinya. PostgreSQL baru memakai volume dan nama
proyek acak. Restore berjalan dalam satu transaksi. Verifikator membaca
rute dan mencocokkan kunci endpoint aktif dengan ciphertext milik tenant
di database menggunakan master key hasil restore. API dan worker tetap
berhenti. Jika operasi gagal, isolasi hasil parsial dan mulai dari
checkout baru setelah diagnosis. Jangan menghapus marker `restoring`
atau membuka pengiriman dari instalasi parsial.

Sebelum membuka pengiriman, cocokkan jumlah event dan delivery penting,
kunci yang mungkin telah dicabut sejak backup, masa berlaku TLS, nama
DNS, IP dan konfigurasi penerima. Hubungkan penerima ke jaringan baru
yang dicetak. Pastikan **riwayat deduplikasi penerima lama** tersedia.
Menjalankan demo di proyek baru akan membuat database penerima kosong.
Jangan gunakan database kosong untuk replay transaksi yang pernah diproses.
Catat event setelah waktu backup yang mungkin hilang dan pengiriman yang
mungkin terulang. Setelah rekonsiliasi, jalankan `make internal-start`
dan `make internal-doctor`, lalu periksa satu pengiriman bertanda tangan
dengan data sintetis sebelum membuka penerbit.

`make test-internal-recovery` menguji perpindahan dengan data sekali pakai.
Latihan lokal tidak menetapkan RPO atau RTO produksi. Ikuti juga
[syarat aktivasi](../release/readiness.md) di lingkungan target.
