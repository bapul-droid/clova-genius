# FAQ Universal RC6.1 (kandidat uji)

## Clova Xiaozhi v1.2.1 Universal RC6.1

Prarilis Windows 10/11 x64 untuk Clova ON+ NL-S300KRL. Unduh ZIP Windows dan .sha256, lalu ekstrak ke folder baru. Label aplikasi adalah **Universal RC6.1 LAB (kandidat uji)**.

### Cara melaporkan masalah

1. Setelah proses berhenti, buka folder tempat ClovaXiaozhiInstaller.exe berada.
2. Buka **log.txt** dan periksa sesi terakhir. Jika folder tidak dapat ditulis, lihat lokasi pada panel log aplikasi. Lokasi cadangan adalah `%LOCALAPPDATA%\ClovaXiaozhiInstaller\log.txt`.
3. Kirim hanya log.txt kepada pengelola. Jangan sertakan backup, kunci, kode aktivasi atau tangkapan layar yang memuat identitas perangkat.

Aplikasi mencatat waktu, versi, mode operasi, tahap, persentase, status dan kode kesalahan yang dikenali. Teks SSH mentah dan isian pengguna tidak disalin. Tidak ada pengiriman otomatis. Riwayat disambung antar sesi. Saat aplikasi dibuka kembali, log di atas 512 KiB diarsipkan. Berkas log.txt milik aplikasi lain tidak ditimpa.

### Update Firmware

Kode UPDATE-SPACE menunjukkan ruang kosong dan ambang dalam KiB. UPDATE-DF berarti kapasitas tidak terbaca. UPDATE-FILE dan UPDATE-LINK menandai masalah struktur. UPDATE-HASH menandai perbedaan klien dengan checkpoint. UPDATE-STALE menandai sisa direktori pembaruan. Pertahankan checkpoint dan jangan menghapus direktori secara manual.

RC6.1 belum diuji secara fisik. Installer tetap dapat menulis NAND saat pemeriksaan lulus. Jangan menjalankan Update atau Fresh Install hanya untuk mendapatkan log. Log tidak mencakup kejadian sebelum versi ini digunakan. Pengguna yang sudah berhasil memakai RC6 tidak perlu memasang ulang firmware.


Fresh Install RC6 lulus pada satu unit dengan penanda 1.1939.33. Update Tier 4 dan Restore Firmware dari Backup belum diuji secara fisik pada RC6.

**Apakah versi pabrik baru otomatis ditolak?**

Tidak. RC6 memeriksa komponen di beberapa lokasi dan memisahkan pustaka OpenSSL sistem dari salinan privat aplikasi vendor. Komponen penting yang hilang, tidak kompatibel atau ambigu tetap menghentikan instalasi.

**Apa arti ECC-FAIL saat backup?**

Peringatan ECC saat membaca mtd0 perlu ditinjau terpisah dari hasil audit mtd1. Simpan semua backup. Jangan menulis ulang bootloader atau melewati penghentian otomatis. Checksum memeriksa salinan berkas dan tidak menjamin setiap halaman NAND terbaca benar.

**Harus memasang v1.0 dulu?**
Tidak. Pilih Fresh Install untuk unit pabrik yang kompatibel, atau Update Firmware untuk Xiaozhi v1.1 dan v1.2. Lihat [panduan](INSTALL.md).

**Mengapa proses berhenti sebelum instalasi?**
Untuk firmware pabrik, periksa kompatibilitas komponen, ECC, struktur dan kapasitas `mtd1`, serta codec Windows. Jangan memaksa pemasangan bila profil berbeda. Untuk pembaruan Tier 4 berlaku pemeriksaan berikut.

**Bagaimana bila transfer terputus setelah `mtd1` dikosongkan?**
Jangan ulangi Fresh Install. Bootloader (`mtd0`), identitas (`mtd2`) dan backup penuh 10 file terverifikasi di PC tetap utuh. Masuk lagi ke RAM Boot lalu jalankan **Restore Firmware dari Backup** dengan memilih backup dari daftar folder induk milik unit tersebut. Mengembalikan firmware dan konfigurasi sesuai backup yang dipilih, bukan selalu firmware asli pabrik.

**Mengapa versi saya benar tetapi update ditolak?**
Nomor versi saja tidak cukup. Installer mencocokkan SHA-256 klien, berkas pendukung di checkpoint dan hasil rekonstruksi. Versi modifikasi, berkas hilang atau ruang kosong sistem 16 MiB atau kurang dapat menghentikan proses. Jangan mengedit manifest, menghapus berkas sistem atau meminjam backup unit lain.

**Tidak terdeteksi setelah 120 detik?**
Pastikan kabel mendukung data, gunakan port langsung tanpa hub dan periksa ID USB. U-Boot memakai WinUSB. Setelah boot RAM, Windows beralih ke adaptor jaringan RNDIS. Jika RNDIS belum muncul, periksa Device Manager. Jangan memasang WinUSB pada adaptor jaringan.

**RAM Boot sukses tetapi muncul ECC?**
Hentikan pembaruan. Simpan hasil audit dan bandingkan dengan backup terverifikasi dari unit yang sama. Jangan mematikan pemeriksaan ECC.

**Kode aktivasi tidak muncul di PC?**
Jika akun sudah aktif, kode baru tidak diperlukan. Jika belum, tekan O untuk mengulang suara Dewi. Tampilan kode di PC bergantung pada LAN dan akses SSH yang sudah dikonfigurasi. Gunakan jaringan yang sama, periksa identitas unit dan jangan membuka SSH ke internet. Jangan membagikan kode atau kunci.

**Wi-Fi atau pairing Bluetooth harus diatur ulang?**
Update tidak mengganti konfigurasi. Jika Wi-Fi berubah, gunakan portal Wi-Fi perangkat dengan menahan Mute saat boot normal hingga ada petunjuk. Gunakan jaringan 2,4 GHz.

**Apa yang aman dikirim saat melaporkan masalah?**
Sebutkan versi lama, versi Windows, tahap terakhir (`[STEP]`) dan pesan kesalahan yang sudah disamarkan. Hapus alamat perangkat, SSID, kode aktivasi, token dan data akun. Jangan unggah backup, konfigurasi atau log lengkap.

**Cara mengakses SSH dari PC atau HP?**
Ikuti [SSH untuk Windows, Linux dan Termux](SSH.md).

**Bisa menambah, mengganti atau mencabut kunci SSH tanpa reflash?**
Bisa. Pilih mode **Configure SSH Access** dan sambungkan Clova lewat USB RAM seperti mode lain. Hanya `/root/.ssh/authorized_keys` dan flag `/etc/xiaozhi/enable_ssh` yang ditulis; Wi-Fi, aktivasi Xiaozhi dan berkas lain tidak diubah. Kolom kunci kosong berarti mencabut akses. Mode ini tidak melakukan reboot otomatis, jadi cabut kabel USB lalu nyalakan ulang Clova sendiri. Unit yang masih memakai firmware pabrik ditolak; jalankan Fresh Install dulu. Kunci yang sudah terdaftar tetap bertahan setelah Update Firmware. Detail dan diagnosa ada di [panduan SSH mode USB](docs/SSH-GUIDE-ID.md).

## Bagaimana cara menghentikan media dengan tombol MIC?
Tekan tombol **MIC dua kali cepat (double-tap)** saat media sedang diputar untuk menghentikan playback secara permanen. Tekan **satu kali (single-tap)** tetap berfungsi seperti biasa untuk mute/unmute mikrofon.

## Apakah Web Intelligence aktif secara bawaan di RC8.1 Public?
Tidak. Pada edisi publik RC8.1, Web Intelligence (`self.web.search` dan `self.web.read`) berstatus **OFF secara bawaan** (`"web_intel_enabled": false` di `/etc/xiaozhi/config.json`). Untuk mengaktifkannya secara opsional, salin `clova-web-rust-arm64` ke `/usr/local/bin/clova-web-rust` lalu centang opsi **"Aktifkan Web Intelligence"** di GUI installer Windows, gunakan flag CLI `-enable-web-intel`, atau ubah `"web_intel_enabled": true` di `/etc/xiaozhi/config.json`.
