# Panduan Universal RC6.1 (kandidat uji)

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


Hanya untuk Clova ON+ NL-S300KRL Amlogic A113X. Fresh Install RC6 lulus pada satu unit dengan penanda 1.1939.33. Update Tier 4 dan Restore Firmware dari Backup belum diuji secara fisik pada RC6.

## Persiapan

Gunakan PC Windows 10/11 x64, hak administrator, kabel USB data, daya stabil, folder backup lokal privat dan minimal 1 GB kosong. Hindari hub USB, sleep dan sinkronisasi folder backup ke cloud. Fresh Install memerlukan Windows PowerShell serta codec MP3 bawaan Windows. Pada edisi N, Media Feature Pack mungkin diperlukan.

Simpan ZIP dan .sha256 berdampingan. Jalankan PowerShell di folder tersebut.

~~~powershell
$zip = 'Clova-Xiaozhi-v1.2.1-Windows-x64-Universal-RC6.1.zip'
$expected = ((Get-Content "$zip.sha256" -Raw).Trim() -split '\s+')[0]
if ((Get-FileHash $zip -Algorithm SHA256).Hash -ne $expected) { throw 'Checksum berbeda. Hentikan.' }
Expand-Archive -LiteralPath $zip -DestinationPath .\ClovaUniversalRC6.1
~~~

Buka folder hasil ekstraksi. Jalankan ClovaXiaozhiInstaller.exe dan periksa label Universal RC6.1 LAB (kandidat uji).

## USB dan RAM Boot

1. Sambungkan satu unit saja. Untuk masuk U-Boot dari kondisi mati, cabut adaptor daya Clova lalu langsung pasang kabel USB data ke PC (tidak perlu menahan tombol Mute).
2. Jika WinUSB diperlukan, gunakan Zadig > Options > List All Devices. Pilih GX-CHIP atau WorldCup Device hanya untuk VID 1B8E PID C003. Pilih WinUSB. Jangan mengganti driver RNDIS.
3. Mulai dengan Test RAM Boot Only. Periksa hasil USB, RNDIS, SSH, model dan ECC secara terpisah. Berhenti bila ada ketidakcocokan atau kerusakan NAND.
4. Tentukan Folder Backup / Restore khusus unit ini. Gunakan mode di bawah yang sesuai.

## Pengguna baru dengan firmware pabrik

Pilih **Fresh Install**, isi SSID 2,4 GHz dan sandi. SSH opsional, baca [panduan SSH](SSH.md). Periksa pilihan sebelum memulai. Proses ini mengganti sistem lama pada `mtd1` tanpa menyentuh bootloader (`mtd0`), identitas (`mtd2`), atau `mtd3`.

Installer membuat backup penuh, memverifikasi 10 checksum dan mencocokkan identitas mtd2. Komponen vendor berasal dari backup unit sendiri. Sistem memeriksa tata letak, dependensi ELF, versi simbol dan modul kernel sebelum penulisan.

**Risiko kehilangan sistem saat listrik terputus.** Fresh Install membersihkan root, var, opt, etc dan usr pada mtd1 sebelum ekstraksi. Pada split-usr, bin, lib dan sbin diganti dengan tautan ke usr. Direktori system/workdir dapat dihapus. Tunggu verifikasi dan reboot selesai. Jika proses terputus, pertahankan backup dan tinjau prosedur Restore Firmware dari Backup untuk unit yang sama.

Peringatan ECC saat membaca mtd0 perlu ditinjau terpisah dari hasil audit mtd1. Simpan semua backup. Jangan menulis ulang bootloader atau melewati penghentian otomatis. Checksum memeriksa salinan berkas dan tidak menjamin setiap halaman NAND terbaca benar.

## Pengguna lama

Pilih **Update Firmware** untuk klien v1.1 atau v1.2 yang cocok. Installer membuat checkpoint sistem dan konfigurasi. Jalur Tier 4 memakai audio unit sendiri dan hanya mengganti klien serta metadata. Jangan pilih Fresh Install untuk mengatasi kegagalan update.

## SSH saja, tanpa reflash

Pilih **Configure SSH Access** bila hanya ingin menambah, mengganti atau mencabut kunci SSH. Mode ini memakai sesi USB RAM yang sama, menulis hanya `/root/.ssh/authorized_keys` dan flag `/etc/xiaozhi/enable_ssh`, dan tidak mengubah Wi-Fi, aktivasi Xiaozhi maupun berkas lain. Isi kolom kunci dengan berkas `.pub` untuk mendaftar atau mengganti; kosongkan untuk mencabut. Unit yang masih memakai firmware pabrik ditolak, jadi jalankan Fresh Install dulu. Mode ini **tidak** melakukan reboot otomatis: cabut kabel USB, lalu cabut dan colokkan kembali adaptor daya Clova. Catat sidik jari host key (SHA256) yang ditampilkan dan cocokkan saat koneksi pertama. Detail di [panduan SSH mode USB](docs/SSH-GUIDE-ID.md).

## Setelah operasi

Jangan cabut kabel sampai proses selesai dan reboot dilaporkan. Khusus mode **Configure SSH Access**, tidak ada reboot otomatis: selesaikan, cabut kabel USB, lalu nyalakan ulang Clova dengan mencabut dan mencolokkan adaptor daya. Setelah itu gunakan adaptor biasa. Periksa Wi-Fi, aktivasi jika diminta, tombol O untuk mengulang kode, percakapan, LED ungu, Bluetooth dan boot normal. Simpan backup.

## Pemulihan

Jika gagal sebelum pengosongan `mtd1`, simpan pesan dan backup ? firmware pabrik masih utuh. **Jika transfer, tautan symlink, verifikasi atau daya terputus setelah pengosongan `mtd1`, JANGAN ulangi Fresh Install.** Bootloader (`mtd0`), identitas (`mtd2`) dan backup penuh terverifikasi di PC tetap utuh.

Masuk kembali ke RAM Boot, pastikan pemeriksaan ECC lulus, lalu pilih **Restore Firmware dari Backup** dan arahkan ke subfolder backup milik unit yang sama berisi `SHA256SUMS.txt` serta `mtd1-system-backup.tar.gz`. Mengembalikan firmware dan konfigurasi sesuai backup yang dipilih, bukan selalu firmware asli pabrik. Gunakan backup penuh dengan identitas `mtd2` jika tersedia. Jangan menulis dump mentah, meminjam backup, atau mengirim folder backup ke pihak lain.

## Konfigurasi Web Intelligence Opsional (RC8.1)
Secara bawaan, Fresh Install RC8.1 menulis `"web_intel_enabled": false` di `/etc/xiaozhi/config.json` (Web Intelligence nonaktif).
- Untuk mengaktifkan via GUI installer Windows: centang **"Aktifkan Web Intelligence (opsional - bawaan OFF)"** di bagian 3 sebelum memulai Fresh Install atau Konfigurasi.
- Untuk mengaktifkan saat instalasi CLI: tambahkan flag `-enable-web-intel`.
- Untuk mengaktifkan manual setelah instalasi:
  1. Salin `optional-integrations/web-intel-rust/bin/clova-web-rust-arm64` ke `/usr/local/bin/clova-web-rust` dengan izin `0755`.
  2. Set `"web_intel_enabled": true` di `/etc/xiaozhi/config.json` lalu restart layanan Xiaozhi.
  3. Opsi lanjutan di `config.json`: `web_intel_bin`, `web_intel_ca_file`, `web_intel_timeout_ms`.
