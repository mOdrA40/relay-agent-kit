# Audit lokal M24 — 29 Desember 2026

Lingkup pemeriksaan meliputi checkout Windows berbasis `857cb1f`,
instalasi internal RC2 dan empat container milik proyek. Pemeriksaan hanya
membaca metadata, checksum, sampel log terbatas dan sumber. Tidak ada
perubahan izin, permintaan aplikasi, koneksi keluar, restart, pengambilan
kunci privat, pemulihan arsip utama atau pemindaian aktif. Dokumen ini
mencatat hasil pada waktu pemeriksaan dan tidak menjamin kondisi berikutnya.

## Akses tulis checkout — tinggi pada saat audit

**Tindak lanjut M25.** Hak tulis langsung checkout telah dibatasi setelah
audit ini. Risiko pada folder induk bersama tetap terbuka. Lihat
[hasil dan batas perlindungan](../runbooks/WINDOWS-ACL.md). Bagian di
bawah mencatat kondisi sebelum perubahan.

Aturan NTFS Allow yang diwarisi memberi **Authenticated Users** (SID
`S-1-5-11`) hak Modify pada direktori induk, checkout, `.git`,
`relay.ps1`, kedua launcher di `bin`, skrip observasi,
`deploy/laptop/storage.ps1` dan `deploy/local/relay.sh`. Tidak terlihat
aturan Deny pada lokasi sampel itu. Tiga tugas Backup, Watchdog dan
Observer menunjuk launcher checkout dengan RunLevel Limited. Akun lain
yang memiliki akses tulis efektif pada host dapat mengubah kode yang
kelak dijalankan dengan akses pemilik ke data privat. Tidak ada bukti
dalam pemeriksaan ini bahwa perubahan semacam itu sudah terjadi.
Status Limited tidak memisahkan eksekusi dari data milik operator.

**Blokir promosi.** Verifikasi hak efektif dan pemilik menggunakan
alat Windows dari lokasi tepercaya. Sebelum koreksi, catat ACL awal,
definisi tugas dan hash program. Dalam jendela perawatan tersendiri,
batasi tulis dan penggantian lokasi eksekusi ke operator, SYSTEM dan
administrator. Periksa hak pada jalur induk dan dependensi termasuk Git,
Bash, Docker CLI, skrip dan launcher. Jangan mengubah ACL folder induk
bersama secara massal. Bila perlu, rencanakan migrasi ke jalur privat
mengikuti prosedur pelepasan dan pendaftaran tugas. Bandingkan berkas
dengan sumber tepercaya, verifikasi ulang akses pemilik, jadwal dan
sampel sehat sebelum menutup temuan. Jangan menghapus marker atau riwayat
M22. Tidak ada perbaikan izin yang dilakukan dalam audit ini.

## Bukti instalasi

| Area | Hasil |
|---|---|
| Data privat | Dari 51 objek state, 3 objek folder recovery dan 17 objek direktori arsip termasuk folder akar, tidak ditemukan Allow selain pemilik atau reparse point. State dan direktori lokal tidak dilacak Git. |
| Arsip | 8 dari 8 arsip cocok dengan SHA-256 pendamping. Backup 09.35.54 WIB juga cocok dengan receipt. Hash mendeteksi perbedaan isi terhadap catatan, tidak membuktikan keaslian bila keduanya diubah. M23 menguji dekripsi dan restore pada data sintetis terpisah. Kunci dan arsip masih pada perangkat yang sama. |
| Port dan jaringan | API hanya dipublikasikan ke 127.0.0.1 port 8181. PostgreSQL, worker dan jurnal tanpa port host. Dua jaringan internal dan satu noninternal teramati. Ini tidak membuktikan kebijakan firewall egress penuh. |
| Hak container | Keempat container sehat dan tidak privileged. API, worker dan jurnal memakai UID non-root, root filesystem read-only dan cap drop ALL. Jurnal memiliki mount tulis. PostgreSQL memiliki volume tulis, root filesystem writable dan tidak memakai drop ALL. UID efektif PostgreSQL tidak diperiksa. |
| Log | Sampel 30 menit, maksimal 250 baris per layanan, berisi 15 baris keseluruhan pada saat pemeriksaan. Nol kecocokan pola sensitif observer. Jurnal tidak mengeluarkan baris dalam sampel. Cakupan terbatas. |
| Paket | Tiga ZIP RC2 lokal cocok dengan SHA256SUMS dan digest yang tercatat dalam PROGRESS.md pada 857cb1f. Paket tidak ditandatangani. Kepercayaan terhadap checkout tetap diperlukan. |

## Tinjauan sumber

- [Autentikasi](../../internal/auth/key.go) dan [query tenant](../../db/queries/tenant.sql)
  memakai token acak, digest dan pemeriksaan pencabutan. [API](../../internal/httpapi/api.go)
  menggunakan tenant dari autentikasi dan membatasi detail log. Periksa
  [query replay](../../db/queries/replay.sql) dan [FK komposit](../../db/migrations/00003_ingestion.sql)
  untuk contoh isolasi. Tinjauan ini mengambil sampel query.
- [Vault](../../internal/webhook/vault.go) menggunakan AES-GCM, nonce acak
  dan data autentikasi terkait tenant, endpoint serta versi. [Tanda tangan](../../internal/webhook/signature.go)
  memakai ID, waktu dan body asli. Rotasi master key otomatis belum tercakup.
- Profil publik memakai [validasi URL](../../internal/webhook/url.go)
  dan [transport](../../internal/webhook/transport.go) dengan validasi DNS
  saat koneksi, IP literal, hostname TLS asli, tanpa proxy atau redirect.
  [Build internal](../../internal/webhook/internal_delivery.go) menggunakan
  [registri](../../internal/registry/load.go), kecocokan tenant dan URL,
  CA privat serta IP yang ditetapkan. Jangan memakai profil internal
  sebagai pengganti kebijakan egress publik.

Keyakinan tinggi untuk metadata lokal yang diamati, sedang untuk cakupan
kode. Tidak ada pengujian firewall aktif, analisis CVE terbaru, uji
lintas akun, pemeriksaan seluruh log atau verifikasi independen asal
binary. Tinjau [persyaratan keamanan](../SECURITY.md) dan [keputusan M24](M24.md)
sebelum rilis.
