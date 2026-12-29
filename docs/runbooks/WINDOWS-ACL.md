# M25 — Hak akses checkout Relay di Windows

Gunakan PowerShell 7.2 atau yang lebih baru pada NTFS sebagai pemilik
instalasi. Pengamat dan tugas terjadwal tetap menggunakan Windows PowerShell
5.1. Skrip ACL hanya untuk checkout Git yang memiliki tiga tugas aktif.
Tidak ada perubahan izin otomatis setiap kali watchdog berjalan.

## Hasil 29 Desember 2026

Checkout aktif mewariskan aturan dari direktori bersama yang memberi
Authenticated Users hak Modify. M25 memutus pewarisan di akar **Relay**
dan memberikan FullControl yang diwariskan kepada pemilik, SYSTEM dan
Administrators. Windows meneruskan aturan ke anak yang mewarisi izin.
Aturan eksplisit tanpa hak tulis yang sudah ada pada anak dapat tetap ada.
Folder state privat memakai batas pewarisan sendiri dan tetap privat.
Pada penerapan, 22.094 objek diperiksa sebelum dan sesudah, jumlah aturan
tulis di luar tiga identitas tersebut turun dari 25.154 ke nol. Angka
aturan mencakup aturan yang hanya diwariskan ke anak.

**Masih NO-GO untuk stable.** DACL induk bersama tidak diubah.
Hak Delete pada direktori induk sendiri dapat memungkinkan penggantian
jalur ke checkout walaupun isi Relay telah dilindungi. Hak ini berbeda
dari DeleteSubdirectoriesAndFiles. Pemeriksa M24 melaporkannya sebagai
`PARENT_ACL`. Tidak ada uji penggantian direktori pada laptop aktif.

Untuk menutup risiko itu tanpa mengubah izin proyek lain, rencanakan
pemindahan ke direktori NTFS privat dengan seluruh rantai induk tepercaya
dalam jendela pemeliharaan setelah observasi. Periksa juga executable
Git, Bash, Docker, PowerShell dan dependensi lain yang dipilih lewat PATH.
Jangan memindahkan folder saat tugas terikat ke lokasi lama. Ikuti prosedur
pelepasan dan pendaftaran ulang [tugas laptop](LAPTOP.md) serta
[observer](OBSERVATION.md), pertahankan riwayat Git dan backup, dan
verifikasi identitas proyek, volume, mount, jalur dashboard dan riwayat
observasi sebelum melanjutkan. Pemindahan belum diuji di instalasi utama.

## Pemeriksaan

Dari root checkout dengan sumber dan launcher yang sudah diverifikasi
secara independen, gunakan pemeriksaan berikut. Jangan menjalankan kode
yang asal atau keutuhannya diragukan dengan hak administrator.

```powershell
pwsh -NoProfile -File tools/laptop-acl.ps1 Audit
powershell.exe -NoProfile -NonInteractive -File tools/laptop-readiness.ps1
```

Audit membaca DACL dan pemilik seluruh pohon, termasuk Git dan file
yang diabaikan Git. Exit 0 berarti tidak ada aturan tulis di luar daftar
yang dipercaya pada pohon itu. Exit nonnol berarti aturan berlebih atau
pemeriksaan gagal. Periksa kegagalan akses, link, pemilik asing dan batas
pewarisan khusus. Ini evaluasi konservatif atas Allow, tanpa simulasi
hak efektif semua akun. M24 juga memeriksa induk langsung dan bukti M22.
Jangan mengunggah hasil inventaris privat.

## Penerapan terencana

Jangan ulangi pada checkout yang sudah terlindungi. Pastikan repositori
tidak digunakan akun lain, tidak ada penulisan bersamaan, tidak ada
maintenance dan ketiga tugas siap. Pilih waktu yang cukup jauh dari
observer dan watchdog. Alat menolak bila pemicu berikutnya kurang dari
90 detik saat diperiksa. Ini pemeriksaan sesaat, bukan kunci terhadap
proses lain. Waktu propagasi bergantung ukuran pohon dan kondisi disk.
Uji lebih dahulu pada fixture yang tidak memerlukan Docker.

```powershell
pwsh -NoProfile -File tests/laptop-acl.ps1
if ($LASTEXITCODE) { throw 'Uji izin gagal' }
pwsh -NoProfile -File tools/laptop-acl.ps1 Protect
```

Simpan `BackupId` dan `Digest` yang dicetak sebelum perubahan di catatan
privat yang tepercaya. Folder `%LOCALAPPDATA%\Relay-ACL-<id>` dibatasi
ke pemilik. `access.json` berisi lokasi, identitas, deskriptor induk
dan inventaris DACL awal, tanpa isi file. SHA-256 di folder yang sama
hanya membantu mendeteksi kerusakan. Bandingkan dengan catatan terpisah.
Inventaris ACL tidak menggantikan backup database atau kunci pemulihan.

Setelah propagasi, periksa hasil Audit, status Git, hash launcher,
definisi tugas dan sampel observer alami berikutnya. Periksa akses
dashboard sebagai pengguna pemilik. Jangan memperluas izin state agar
akun lain dapat membaca dashboard. Saat ada kegagalan parsial, hentikan
perubahan lain dan periksa ACL sebelum memutuskan pemulihan.

## Pemulihan khusus insiden

Restore dapat membuka kembali hak tulis lama. Lakukan hanya setelah
memastikan pemilik, lokasi dan izin induk sama, serta mendapat persetujuan
untuk mengembalikan izin. Gunakan ID lengkap dan SHA-256 tepercaya dari
saat Protect dijalankan. Jangan mengambil keduanya dari pihak tak tepercaya.

```powershell
$id = Read-Host 'BackupId lengkap'
$sha = Read-Host 'SHA-256 awal'
pwsh -NoProfile -File tools/laptop-acl.ps1 Restore -BackupId $id -Digest $sha
```

Restore memasang kembali DACL akar yang berubah, lalu Windows meneruskan
pewarisan. Tidak ada penyalinan buta ACL tiap file, perubahan pemilik,
SACL, folder induk atau folder privat. Perubahan eksplisit pada anak yang
dibuat belakangan memerlukan tinjauan tersendiri. Cek ulang inventaris,
status tugas dan [keputusan M24](../release/M24.md). Uji rollback M25
hanya di fixture. Checkout aktif tetap terlindungi.
