# M19 — Audit operasi lokal, 26 Desember 2026

## Keputusan dan ruang lingkup

Profil ini untuk penggunaan internal terbatas pada satu laptop tepercaya.
Gunakan satu worker, Docker Desktop Linux aktif, sesi Windows pemilik aktif,
serta penerima dengan inbox persisten dan deduplikasi. Mulai dari 5 event
per detik untuk dua penerima cepat. Uji beban sebenarnya sebelum menaikkan
laju. Belum ada tenant atau rute nyata pada saat pemeriksaan.

**Jangan gunakan untuk layanan publik, data pelanggan, atau target 24/7.**
Belum ada bukti pemulihan setelah kehilangan perangkat, pengujian penerima
nyata atau operasi berkelanjutan. Persyaratan rilis publik tetap berlaku.
Ini audit perubahan dan pengujian regresi lokal, bukan pentest independen.

## Uji pembanding

Satu putaran pada laptop [M18](laptop-capacity.md), Docker Linux 2 vCPU
dan 3,83 GiB RAM, PostgreSQL 18.7 dengan fsync dan synchronous_commit aktif.
Body 1.024 byte, HTTPS bertanda tangan ke dua penerima lokal. CPU, memori,
pool dan kuota tetap. [ADR 0006](../adr/0006-laptop-endpoint-cap.md)
menjelaskan perubahan dari 16 slot bersama menjadi 32 dengan batas 28
per pasangan tenant dan endpoint. Interval idle per loop tetap sekitar
15,6 ms. Lihat [prosedur](../TESTING.md#m19-regression-gate).

| Aliran | Event | Pengiriman | p95 API (ms) | p50 / p95 / p99 pengiriman (ms) | Percobaan ulang |
|---|---:|---:|---:|---|---:|
| Pemanasan | 50 | 100 | 32,141 | 52 / 70 / 88 | 0 |
| Normal 10/s | 600 | 1.200 | 13,747 | 38 / 60 / 75 | 0 |
| Campuran, normal 2/s | 60 | 120 | 14,666 | 46 / 77 / 106 | 0 |
| Campuran, lambat 8/s | 240 | 240 | 17,220 | 5.356 / 7.859 / 7.981 | 240 |
| Beban berlebih, normal 2/s | 24 | 48 | 14,687 | 64 / 5.367 / 5.427 | 0 |
| Beban berlebih, lambat 14/s | 168 | 168 | 23,007 | 11.461 / 13.739 / 14.272 | 168 |

- P95 normal tanpa gangguan berubah dari 56 menjadi 60 ms. P95 normal
  dalam trafik campuran turun dari 15.012 menjadi 77 ms. Pada fase ini
  p95 per penerima sebesar 74 ms untuk orders dan 77 ms untuk billing.
- Pada beban berlebih, sampel menunjukkan 28 slot orders terpakai dan
  62 pekerjaan orders jatuh tempo menunggu. P95 normal orders 5.386 ms,
  billing 77 ms. Seluruh pengiriman selesai sekitar 12,8 detik setelah
  event lambat terakhir. Satu penerima yang penuh tetap harus mengatasi
  antreannya sendiri. Dua penerima lambat dapat memenuhi seluruh worker.
- Nol slot penguji terlewat dan nol kesalahan penerimaan. Seluruh ID
  cocok dengan inbox dan efek bisnis masing-masing, 1.142 di orders dan
  734 di billing. Tujuh container tetap hidup tanpa OOM atau restart.
  Hasil ini tidak menjamin efek tunggal pada penerima lain.

## Kontrol yang diperiksa

- API terikat pada 127.0.0.1 port 8181. PostgreSQL dan worker tanpa port
  host. Jaringan database dan penerima berstatus internal. Pengguna dengan
  akses Docker dan akses tulis checkout harus dipercaya. Tidak ada perubahan
  ke validasi TLS, tanda tangan atau kebijakan tujuan publik.
- Endpoint penuh dilewati sebelum reservasi. Pekerjaan tertunda tidak
  menghabiskan percobaan. Uji PostgreSQL memeriksa kelanjutan tenant lain
  dan pengambilan kembali pekerjaan setelah slot bebas.
- Status online dan backup Windows memeriksa pasangan sertifikat dan kunci.
  Kedua tugas memiliki batas enam jam. CA yang salah tidak lagi meninggalkan
  file sementara di direktori lock. Bila backup gagal setelah jeda, periksa
  penyebab sebelum melanjutkan sesuai [runbook laptop](../runbooks/LAPTOP.md).
- Arsip dan kunci pada laptop yang sama rentan hilang bersamaan. Simpan
  salinan arsip, digest tepercaya dan kunci secara terpisah di media offline.
  [Database penerima](../runbooks/RECEIVER.md) memerlukan backup sendiri.
  Sebelum memakai data penting, uji pemulihan salinan tersebut beserta
  riwayat deduplikasi. Pantau umur backup, ruang disk dan antrean. Selama
  laptop tidur atau Docker ditutup, pengiriman dan pemulihan ikut menunggu.

## Aktivasi dan pemulihan

Container PostgreSQL lama tetap berjalan saat API dan worker diganti.
Image lama disimpan dengan tag `before-m19`. Versi aplikasi tetap
`v0.2.0-rc.1` dari checkout lokal. Pada 08.43 waktu laptop, tugas Backup
Windows dijalankan manual melalui Task Scheduler dan selesai dengan kode 0.
Digest cocok, kedua bagian CMS berhasil didekripsi dan diautentikasi tanpa
menulis plaintext ke disk. Ketiga layanan kembali sehat. Pengujian restore
terpisah memakai data sintetis ke volume baru. Database dan konfigurasi
pulih dalam 24 detik, pengiriman tertunda terverifikasi dalam 62 detik
sejak awal restore. Durasi tersebut tidak menjamin waktu pemulihan data nyata.
