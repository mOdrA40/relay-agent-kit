# Penerima PostgreSQL untuk simulasi lokal

Ikuti [panduan internal](INTERNAL.md) dari root checkout. Bangun ulang
image penerima lama sebelum beralih dari demo M14. ID yang sebelumnya
hanya berada di RAM tidak ikut dipindahkan. Gunakan data sintetis baru.

```bash
docker build -f examples/internal/receiver/Dockerfile -t "$project-receiver" .
bash examples/internal/receiver.sh orders "$tenant" 172.30.80.10
docker exec "$project-orders-db" psql -U postgres -Atc 'SELECT count(*) FROM effects'
```

Setiap nama layanan memiliki satu tenant, satu database PostgreSQL
terpisah, satu volume bernama (misalnya `$project-orders-data`) dan satu
jaringan Docker internal khusus database. Port database tidak dipublikasikan.
Koneksi SQL tanpa TLS terbatas pada jaringan demo tersebut. Receiver hanya
mendapat kunci endpoint miliknya, sertifikat dan kunci TLS, serta kata sandi
role consumer. Operator Docker memiliki akses administratif. Jangan
menggunakan profil ini untuk produksi.

Setelah verifikasi HMAC dan timestamp, satu pernyataan SQL memasukkan
Webhook-Id baru ke `inbox` dan mencatat transaksi sintetis di `effects`.
Konflik ID menghasilkan 204 tanpa entri baru. Kegagalan database, termasuk
hasil commit yang tidak diketahui, menghasilkan 503. Pengiriman ulang aman
selama ID masih tersimpan. Tabel `retries` hanya untuk menyimulasikan 503
pertama pada payment.success. payment.failed ditolak dengan 400.
payment.slow menunda respons sesudah commit.

Untuk aplikasi sendiri, ganti pencatatan di effects dengan transaksi bisnis
lokal yang sesuai. Gunakan kunci bisnis tambahan jika dua event berbeda
bisa merujuk ke pembayaran yang sama. Untuk tindakan eksternal seperti
pengiriman surel, gunakan outbox transaksional dan idempotensi tujuan.
Pengiriman Relay tetap at-least-once dan urutan bisa berubah.

## Berhenti dan mulai kembali

```bash
docker stop "$project-orders"
docker stop "$project-orders-db"
bash examples/internal/receiver.sh orders "$tenant" 172.30.80.10
```

Ulangi untuk billing dengan IP layanan yang sesuai. Jalankan kembali
skrip hanya setelah container receiver lama berhenti. Skrip menghidupkan
database lama dan menolak penggunaan lintas tenant. Jika volume, container
database atau kredensial hilang, hentikan pengiriman dan periksa instalasi.
Jangan menghapus direktori state untuk memaksa reset.

Simpan state privat `.relay-receivers/` dan database masing-masing aplikasi
secara terpisah dari backup Relay. Restore Relay ke proyek baru tidak
menyalin riwayat penerima. Pastikan riwayat penerima sudah dipulihkan
sebelum mengizinkan replay. Tabel contoh tidak memiliki proses penghapusan
berkala. Pantau ruang disk dan pertahankan riwayat selama seluruh jendela
retry, replay manual dan pemulihan yang diizinkan.
