# Observasi Relay di laptop Windows

## Membaca hasil

Buka `.relay-internal/observation/report.md` dari checkout aktif. Baris paling
bawah menunjukkan hari lokal terakhir. Bandingkan waktu pemeriksaan dengan
waktu sampel online terakhir. Saat Docker ditutup, angka layanan pada laporan
berasal dari sampel sebelumnya. Detail mesin tersimpan dalam `status.json`.
Keduanya privat, dengan satu salinan sebelumnya dan ringkasan 31 hari tercatat.
Jangan mengunggah folder state. Tidak ada pengiriman metrik keluar laptop.

```powershell
Get-Content .\.relay-internal\observation\report.md
.\deploy\laptop\observe-task.ps1 status
.\deploy\laptop\tasks.ps1 status
```

Observer memeriksa setiap 15 menit selama sesi pemilik aktif. Saat laptop
tidur atau logout bisa ada jeda. Hanya selisih dua pemeriksaan online
berurutan berjarak sampai 20 menit yang dihitung sebagai estimasi waktu
aktif. Selisih yang melintasi tengah malam masuk hari sampel kedua.
Jeda panjang dan waktu Docker tertutup tidak dihitung sebagai jam uji.
Kolom dilewati menghitung pemeriksaan yang sempat berjalan tanpa sampel
online. Interval saat mesin mati tidak punya sampel.

Mode `offline`, `paused` dan `maintenance` menghentikan pengambilan sampel
layanan dan uji sintetis. Jangan menghapus lock. Observer tidak memulai
Docker dan tidak memulihkan layanan. Pemulihan dan backup tetap dikelola
dua tugas lama sesuai [panduan laptop](LAPTOP.md). Penutupan Docker
bisa menunda backup sampai watchdog memulihkan layanan. Biarkan backup
selesai sebelum menutup Docker.

## Aktivasi dan penghentian

Gunakan checkout tepercaya yang sudah memiliki instalasi internal aktif
dan jurnal Git, Git for Windows, Go 1.27.5, Docker Desktop Linux serta
Compose yang mendukung `!reset`. Ini tambahan untuk checkout, terpisah
dari ZIP RC2 yang sudah dibangun. Tugas menjalankan kode dari checkout
dengan hak terbatas pengguna. Pertahankan lokasi dan izin folder.

```powershell
go build -trimpath -buildvcs=false -ldflags=-H=windowsgui -o bin/relay-observe.exe ./tools/observe
if ($LASTEXITCODE -ne 0) { throw 'Build gagal' }
.\deploy\laptop\observe-task.ps1 install
.\deploy\laptop\observe-task.ps1 run
```

`run` meminta satu pemeriksaan lewat Task Scheduler. Lihat `status` sesudah
selesai. Hasil 267009 berarti masih berjalan, 0 berarti tidak ada peringatan
pada pemeriksaan itu. Kode 1 berarti periksa laporan, stempel waktu, identitas
instalasi dan registrasi tugas. Jika watchdog terlambat lebih dari 20 menit,
periksa sesi pengguna dan kondisi mesin. Observer tidak mengubah kedua tugas
sebelumnya. Untuk melepas observer saja, tunggu prosesnya selesai, lalu pakai
`.\deploy\laptop\observe-task.ps1 remove`. Lepas sebelum pindah checkout atau
mengganti instalasi. Riwayat tetap tersedia. Pemasangan ulang melanjutkan
periode yang sama.

## M21 — Arti peringatan

- Periksa layanan yang tidak sehat, restart, OOM atau perubahan identitas.
  Perubahan waktu mulai layanan saat backup baru terdeteksi bisa normal.
  Konfirmasi dengan riwayat tugas sebelum menyimpulkan terjadi crash.
- Periksa antrean yang melewati jadwal lebih dari 60 detik, lease kedaluwarsa,
  pengiriman terminal gagal, atau setidaknya 10 retry yang mencapai 10%
  dari upaya dalam 24 jam. Lihat `status.json` untuk angka mentah.
- Periksa disk Docker saat penggunaan mencapai 85% dan disk arsip saat
  tersisa kurang dari 5 GiB. Bandingkan RAM puncak dan ukuran database
  antarhari dengan volume transaksi.
- Tinjau arsip yang checksum-nya tidak cocok, tertunda atau lebih tua dari
  36 jam saat online. Pemeriksaan SHA-256 tidak membuktikan dekripsi atau
  restore. Ikuti [prosedur pemulihan](INTERNAL-RECOVERY.md) untuk uji terpisah.
- Perbarui sertifikat sebelum kedaluwarsa. Peringatan muncul di bawah 14 hari.
  Sinyal log memakai pola pada maksimal 250 baris per layanan selama 30 menit.
  Selidiki temuan secara lokal. Jangan menyalin rahasia ke tiket atau laporan.
  Ketiadaan sinyal bukan audit menyeluruh.

## M22 — Batas uji dan keputusan

Uji berjalan saat sampel pertama sehat, lalu setelah enam jam aktif yang
teramati, atau pada hari lokal baru bila enam jam kalender telah berlalu sejak
uji sebelumnya. Peringatan atau pekerjaan pemeliharaan menunda uji.
Setiap putaran memakai image yang sudah ada, jaringan privat sementara
`172.30.88.0/24`, port loopback acak, Git sintetis, kredensial baru,
PostgreSQL terpisah dan jurnal HTTPS bertanda tangan. Dua commit dikirim,
lalu commit kedua dikirim ulang dengan kunci sama. Hanya putaran dengan dua
event, dua pengiriman sukses, dua bukti penerimaan cocok dan cleanup sukses
yang menambah total terverifikasi. Ini uji berkala dengan instalasi sementara.
Tidak ada trafik uji yang ditulis ke database utama.

Jika proses terputus, pemeriksaan berikutnya menandainya sebagai kegagalan.
`soak_cleanup_required` menahan uji bila ada volume berlabel
`relay.soak.owner` atau pengecekan volume gagal. Periksa `docker volume ls
--filter label=relay.soak.owner` dan identitas proyek terkait. Jangan melakukan
prune global atau menghapus volume utama dan volume profil lama. Perbaiki
kondisi penyebabnya sebelum melanjutkan.

Tinjau setelah tujuh hari kalender dari sampel online pertama. Uji sintetis
berhenti setelah 14 hari kalender, monitoring tetap aktif. Tidak ada promosi
versi otomatis. Tinjau jam aktif, hari dengan sampel, pertumbuhan RAM dan DB,
siklus backup, pemulihan setelah Docker dibuka, serta semua peringatan.
Selidiki setiap kegagalan, efek ganda, kehilangan event, crash, OOM,
antrean macet dan sinyal rahasia. Bila bukti kurang, tunda keputusan stable.
Periode ini tidak membuktikan operasi 24/7 atau pemulihan saat laptop hilang.
