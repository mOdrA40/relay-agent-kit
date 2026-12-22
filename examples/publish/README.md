# Mencoba publish dua kali

Gunakan Go 1.27.5 dan Relay lokal yang Anda kendalikan di `127.0.0.1:8080`.
Pilih tenant uji baru tanpa endpoint. Simpan hanya token `rlk_` dari
`admin key create` di berkas pribadi di luar repositori, tanpa UUID atau
tanda kutip. Gunakan izin 0600 pada Linux atau batasi ACL ke akun Anda
di Windows. Jangan masukkan token ke argumen perintah atau riwayat shell.

Dari root repositori di PowerShell

```powershell
$env:RELAY_EXAMPLE_TOKEN_FILE = "$HOME\relay-demo.key"
go run examples/publish/main.go
```

Di Bash

```sh
RELAY_EXAMPLE_TOKEN_FILE="$HOME/relay-demo.key" go run examples/publish/main.go
```

Program mengirim `order.created` lalu mengulanginya setelah respons 202
pertama. Kedua POST memakai byte identik dan kunci tetap
`relay-example-order-001`. Program memeriksa bahwa ID event dan jumlah
delivery sama. Nol delivery sah bila tidak ada subscriber. Respons 202
menandakan penerimaan oleh Relay, bukan keberhasilan pengiriman webhook.

Jika respons hilang atau terjadi 503, jalankan ulang tanpa mengubah
kunci atau payload. Untuk event bisnis baru gunakan kunci baru. Respons
409 menandakan kunci yang sama pernah dipakai dengan byte berbeda.
Cabut key uji sesudah selesai. Contoh ini khusus localhost tanpa proxy
atau redirect. Kedua perintah juga berlaku dari root hasil ekstraksi ZIP.
Untuk menguji tanpa Relay dari repositori, jalankan `go test ./examples/publish`.
