# Tutorial Facebook — Akses SSH Clova ON+ lewat USB (tanpa reflash)

> Draf untuk digunakan setelah RC6 tersedia di halaman rilis resmi.

Teks di bawah ini siap disalin ke postingan Facebook (grup pengguna Clova / Xiaozhi). Gaya bahasa dibuat
santai, langkahnya tetap lengkap, dan bagian peringatan jangan dihapus.

---

## Versi postingan

**Judul: Cara pasang SSH ke Clova ON+ tanpa reflash — cukup lewat kabel USB**

Halo semuanya 👋

Mulai versi berikutnya, installer Clova Xiaozhi punya mode baru: **Configure SSH Access**. Jadi kalau kamu
cuma mau menambah, mengganti, atau mencabut kunci SSH, tidak perlu Fresh Install dan tidak perlu menyentuh
Wi-Fi maupun aktivasi Xiaozhi. Cukup lewat kabel USB, satu menit selesai.

Cari **Universal RC6** dan berkas .sha256 di [halaman rilis resmi](https://github.com/bapul-droid/clova-genius/releases). Cocokkan checksum dan pilih Configure SSH Access. Simpan backup unitmu.

Yang penting diketahui dulu:

- **Tanpa password root.** Dropbear di Clova hanya menerima kunci (key-only). Tidak ada password default
  yang bisa ditebak.
- **Tanpa kunci privat di installer.** Installer cuma menerima berkas `.pub` (kunci publik) milikmu.
- **Wi-Fi dan aktivasi tidak diubah.** Yang ditulis hanya dua berkas: daftar kunci dan penanda SSH aktif.
- **Tidak ada reboot otomatis.** Setelah selesai, kamu sendiri yang mencabut-colok adaptor daya.
- Unit harus **sudah memakai sistem Xiaozhi**. Unit yang masih firmware pabrik akan ditolak (jalankan
  Fresh Install dulu).
- Mode ini, autentikasi key-only, monitoring realtime dan percakapan Xiaozhi sudah **lulus pengujian fisik**.

### 1) Bikin kunci di PC/HP kamu

Kunci privat disimpan di perangkatmu saja. Yang dibawa ke installer cuma file `.pub`.

**Windows (PowerShell):**

```powershell
ssh-keygen -t ed25519 -f "$HOME\.ssh\clova_ed25519"
Get-Content "$HOME\.ssh\clova_ed25519.pub"
ssh-keygen -lf "$HOME\.ssh\clova_ed25519.pub"
```

**Linux:**

```sh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
ssh-keygen -lf ~/.ssh/clova_ed25519.pub
```

**Android (Termux):**

```sh
pkg install openssh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
termux-setup-storage
cp ~/.ssh/clova_ed25519.pub ~/storage/downloads/
```

Beri frasa sandi kalau mau lebih aman, dan **catat nilai `SHA256:...`** yang muncul dari `ssh-keygen -lf`.

### 2) Daftarkan lewat USB

1. Tutup Clova (cabut adaptor), sambungkan kabel USB data ke PC, lalu nyalakan Clova.
2. (Disarankan) jalankan **Test RAM Boot Only** dulu — ini tidak menulis apa pun ke NAND.
3. Pilih mode **Configure SSH Access**.
4. Klik **Pilih .pub** → pilih file `clova_ed25519.pub` (satu baris diawali `ssh-ed25519`).
5. Klik **MULAI PROSES**. Muncul konfirmasi berisi sidik jari kunci kamu — pastikan itu kunci kamu, lalu
   pilih **Yes**.
6. Installer menampilkan **sidik jari host key perangkat**. **Catat!** Ini identitas Clova kamu.
7. Cabut kabel USB → cabut dan colok lagi adaptor daya Clova → tunggu ±30 detik sampai LED hijau.

Mau **mencabut** akses SSH? Pilih mode yang sama tapi **kosongkan kolom kunci**, lalu konfirmasi. Mau
**ganti** kunci? Ulangi langkah di atas dengan `.pub` baru — kunci lama langsung tidak berlaku.

### 3) Cari IP Clova di router

Buka daftar klien DHCP router, cari perangkat baru bernama `clova-on-plus`, dan **cocokkan MAC-nya** dengan
unitmu. Pakai jaringan **2,4 GHz**, bukan jaringan tamu. Kalau bisa, kunci IP-nya lewat DHCP reservation.
Jangan pernah membuka port 22 ke internet.

### 4) Masuk dari terminal

```sh
ssh -o IdentitiesOnly=yes -i ~/.ssh/clova_ed25519 root@IP-CLOVA-KAMU
```

Windows: ganti bagian `-i` menjadi `"$HOME\.ssh\clova_ed25519"`.

Saat koneksi pertama muncul pertanyaan host key, **bandingkan dengan sidik jari yang kamu catat di langkah 6**.
Harus sama persis. Kalau beda, jangan ketik `yes`.

Cek cepat setelah masuk:

```sh
cat /etc/clova-release
uptime
exit
```

### Kalau ada masalah

- **`Permission denied (publickey)`** → kunci di PC beda dengan yang terdaftar. Cek dengan `ssh -v`, lalu
  daftarkan ulang file `.pub` yang benar. Pastikan akun `root` dan pakai `-o IdentitiesOnly=yes`.
- **`Connection refused`** → SSH belum aktif. Daftarkan ulang kuncinya lewat USB.
- **`Connection timed out`** → IP berubah, PC di jaringan tamu, atau Clova belum selesai boot.
- **`Host key verification failed`** → sidik jari di komputer beda dengan perangkat. Pastikan dulu unitnya
  benar (cek MAC). Kalau unitnya memang pernah di-Fresh Install, hapus entri lama: `ssh-keygen -R IP-CLOVA`.

### Peringatan (tolong dibaca)

- Jangan pernah membagikan atau mengunggah **kunci privat**, file backup, kode aktivasi, token, `client-id`,
  MAC lengkap, atau SSID.
- Isi `/tmp/xiaozhi-live.log` biasanya berisi data sensitif — kalau minta bantuan, potong bagian itu dulu.
- Jangan menyalin kunci privat ke speaker atau flashdisk "biar gampang".
- Kalau Clova mau dijual atau dipindah tangan, **cabut dulu kunci SSH kamu**.

Panduan lengkap untuk diagnosis dan keamanan ada di dokumen `docs/SSH-GUIDE-ID.md` di dalam paket.

---

## Catatan untuk peninjau (jangan ikut diposting)

- Fresh Install RC6 lulus pada satu unit dengan penanda 1.1939.33. Update Tier 4 dan Restore Firmware dari Backup belum diuji secara fisik pada RC6.
- Tautan unduhan hanya ke halaman release resmi. Jangan mengunggah ulang ZIP atau membagikannya lewat
  postingan, dan jangan pernah membagikan kunci privat, backup, kode aktivasi atau log mentah.
