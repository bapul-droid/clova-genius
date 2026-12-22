# Panduan Akses SSH Clova ON+ — Mode USB "Configure SSH Access"

> Universal RC6 LAB. Fresh Install RC6 lulus pada satu unit dengan penanda 1.1939.33. Update Tier 4 dan Restore Firmware dari Backup belum diuji secara fisik pada RC6.

Panduan ini untuk mode **Configure SSH Access**: mendaftarkan, mengganti atau mencabut kunci SSH langsung
lewat kabel USB, tanpa reflash dan tanpa mengubah Wi-Fi maupun aktivasi Xiaozhi. Untuk SSH lewat LAN
setelah boot normal, lihat juga [SSH Windows, Linux dan Termux](../SSH.md).

## 0. Apa yang sebenarnya diubah

| Diubah | Tidak diubah |
|---|---|
| `/root/.ssh/authorized_keys` (0600, folder 0700) | Wi-Fi dan `/etc/xiaozhi/wpa_clova.conf` |
| Flag `/etc/xiaozhi/enable_ssh` (0644) | `config.json`, OTA URL, wake word, Device Plane WS |
| — | Aktivasi Xiaozhi, client-id, pairing Bluetooth |
| — | Bootloader, kernel, komponen vendor |

Mode ini **tidak** memakai password root dan **tidak** membawa kunci privat apa pun. Dropbear di perangkat
dijalankan dengan opsi key-only (`-s -g -j -k`): hanya kunci yang terdaftar di `authorized_keys` yang bisa
masuk, dan port forwarding dimatikan. Installer hanya pernah menerima **public key** Anda.

Unit yang tidak menjalankan sistem Xiaozhi (firmware pabrik) **ditolak** oleh mode ini, karena tidak ada
`/etc/xiaozhi` maupun `/etc/clova-release` untuk dibaca. Untuk unit pabrik, jalankan Fresh Install dulu.

## 1. Buat pasangan kunci di perangkat yang akan dipakai masuk

Simpan kunci **privat** di perangkat ini saja. Yang disalin ke PC Windows hanya berkas `.pub`. Jangan pernah
mengirim, mengunggah atau menaruh kunci privat di speaker, arsip backup atau grup obrolan.

### Windows 10/11 (PowerShell)

Pastikan OpenSSH Client aktif di Optional Features.

~~~powershell
Get-Command ssh, ssh-keygen
New-Item -ItemType Directory -Force "$HOME\.ssh" | Out-Null
ssh-keygen -t ed25519 -f "$HOME\.ssh\clova_ed25519"
Get-Content "$HOME\.ssh\clova_ed25519.pub"
ssh-keygen -lf "$HOME\.ssh\clova_ed25519.pub"
~~~

### Linux

~~~sh
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
ssh-keygen -lf ~/.ssh/clova_ed25519.pub
~~~

### Android (Termux)

~~~sh
pkg install openssh
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
termux-setup-storage
cp ~/.ssh/clova_ed25519.pub ~/storage/downloads/
~~~

Catat nilai `SHA256:...` dari `ssh-keygen -lf`. Nilai itu adalah sidik jari **kunci Anda** dan berguna untuk
memastikan kunci yang benar-benar terdaftar. Jangan menimpa berkas yang sudah ada; kalau nama sudah dipakai,
pakai pasangan lama yang Anda kuasai atau pilih nama lain.

## 2. Daftarkan public key lewat USB

1. Tutup Clova (cabut adaptor), sambungkan kabel USB data ke PC, lalu nyalakan Clova sehingga installer
   menangkap mode RAM Boot. Disarankan menjalankan **Test RAM Boot Only** dulu (tanpa menulis NAND).
2. Pilih mode **Configure SSH Access**. Kolom *SSH Maintenance (Ed25519 .pub)* menjadi aktif.
3. Klik **Pilih .pub** dan pilih berkas `.pub` (satu baris diawali `ssh-ed25519`). Untuk Linux/Termux, salin
   hanya berkas `.pub` ke PC.
4. Klik **MULAI PROSES** dan baca konfirmasi: dialog menyebutkan sidik jari kunci yang akan didaftarkan.
   Setuju hanya jika sidik jari itu milik kunci Anda.
5. Installer memasang kunci dan menampilkan **sidik jari host key perangkat (SHA256)**. **Catat nilai ini** —
   itulah identitas Clova Anda saat koneksi pertama.
6. **Tidak ada reboot otomatis.** Cabut kabel USB, lalu cabut dan colokkan kembali adaptor daya Clova.
   Tunggu sekitar 30 detik sampai LED hijau (STANDBY).

Mengganti kunci: ulangi langkah yang sama. Isi `authorized_keys` akan diganti, jadi kunci lama **langsung
tidak berlaku**. Pastikan kunci baru sudah bisa dipakai sebelum menghapus kunci lama di PC.

Mencabut akses: pilih mode yang sama tetapi **kosongkan kolom public key**. Dialog akan menjelaskan bahwa
`authorized_keys` dan flag `enable_ssh` dihapus. Setelah Clova menyala berikutnya, Dropbear tidak dijalankan
sama sekali.

Bila proses gagal di tengah jalan, installer mengembalikan isi `authorized_keys` dan flag ke keadaan
sebelumnya, sehingga unit tidak ditinggalkan dalam kondisi setengah jadi.

## 3. Dapatkan alamat IP dari router

1. Buka daftar klien DHCP router dan cari perangkat baru bernama `clova-on-plus` (atau nama yang Anda
   tetapkan). **Cocokkan MAC-nya** dengan unit yang baru dikonfigurasi — jangan menebak dari nama saja.
2. Untuk Clova, gunakan jaringan **2,4 GHz**. Jaringan tamu (guest) sering memisahkan klien sehingga PC
   tidak bisa menghubungi speaker.
3. Sangat disarankan mengunci alamat lewat *DHCP reservation* agar IP tidak berpindah.
4. **Jangan** meneruskan (port forward) port 22 ke internet dan jangan memakai jaringan publik.

## 4. Koneksi pertama dan verifikasi

Ganti `192.0.2.10` dengan IP Clova Anda.

Windows PowerShell:

~~~powershell
ssh -o IdentitiesOnly=yes -i "$HOME\.ssh\clova_ed25519" root@192.0.2.10
~~~

Linux atau Termux:

~~~sh
ssh -o IdentitiesOnly=yes -i ~/.ssh/clova_ed25519 root@192.0.2.10
~~~

Saat koneksi pertama muncul pertanyaan host key, **bandingkan sidik jarinya dengan nilai yang dicatat pada
langkah 2**. Harus sama persis. Kalau berbeda, jangan ketik `yes` — periksa dulu IP dan MAC unit.

Setelah masuk, perintah berikut hanya membaca:

~~~sh
cat /etc/clova-release
uptime
cat /proc/net/dev | head -n 5
exit
~~~

Gunakan `-o IdentitiesOnly=yes` supaya SSH tidak mencoba kunci lain. Bila kunci Anda memakai frasa sandi,
OpenSSH di terminal akan memintanya; diagnostik LAN bawaan installer belum mendukung kunci berfrasa sandi.

## 5. Diagnosa dasar

| Gejala | Kemungkinan penyebab | Tindakan |
|---|---|---|
| `Permission denied (publickey)` | Kunci di PC berbeda dengan yang terdaftar, atau memakai akun selain `root` | Jalankan `ssh -v` untuk melihat kunci mana yang ditawarkan; daftarkan ulang `.pub` yang benar. Pastikan `IdentitiesOnly=yes`. |
| `Connection refused` | Dropbear tidak berjalan: flag `enable_ssh` atau `authorized_keys` kosong/hilang | Daftarkan ulang kunci lewat mode USB. |
| `Connection timed out` | IP berubah, klien di jaringan tamu/terisolasi, atau Clova masih boot | Cek DHCP router, tunggu LED hijau, pakai 2,4 GHz. |
| `Host key verification failed` | Sidik jari tersimpan di `known_hosts` tidak cocok dengan perangkat sekarang | Cocokkan dulu dengan catatan sidik jari Anda. Bila unitnya memang diganti, hapus entri lama: `ssh-keygen -R 192.0.2.10`. |
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | Sama seperti di atas, biasanya IP dipakai unit lain | Jangan lanjutkan sebelum identitas unit dipastikan lewat MAC. |
| Koneksi berhasil lalu terputus | Jaringan/Wi-Fi tidak stabil atau unit reboot | Cek log router dan catu daya. |

Melihat log runtime perangkat secara privat (hanya dari jaringan Anda sendiri):

~~~sh
tail -n 60 /tmp/xiaozhi-live.log
~~~

Jangan mengunggah isi log mentah: biasanya berisi SSID, alamat IP, kode aktivasi dan token.

## 6. Ganti atau cabut kunci

- **Ganti**: jalankan mode USB lagi dengan `.pub` baru. Kunci lama langsung tidak berlaku.
- **Cabut**: jalankan mode USB dengan kolom kunci kosong, lalu nyalakan ulang Clova. Untuk memastikan,
  `Connection refused` setelah reboot berarti SSH sudah mati.
- Kunci yang sudah terdaftar **tetap ada** setelah Update Firmware Tier 4, karena pembaruan hanya mengganti
  binary klien dan penanda rilis, bukan berkas SSH.

## 7. Keamanan dan redaksi data

- Jangan pernah membagikan atau mengunggah kunci privat, arsip backup, `authorized_keys`, kode aktivasi,
  token, `client-id`, MAC lengkap atau SSID.
- Jangan menyalin kunci privat ke speaker, flashdisk, atau komputer orang lain "supaya mudah".
- Jangan membuka port 22 ke internet. Akses hanya dari LAN tepercaya.
- Saat melaporkan masalah, tulis versi, versi Windows, tahap terakhir, dan pesan kesalahan yang sudah
  disamarkan (`<IP>`, `<SSID>`, `<token>`).
- Bila unit dijual atau dipindahkan, cabut kunci Anda lebih dulu.

## 8. Batas yang belum diuji

- Mode SSH lewat USB, autentikasi key-only dan verifikasi sidik jari host key sudah diuji pada perangkat fisik.
- Pengujian USB dan SSH fisik berasal dari versi sebelumnya.
- Sidik jari host key hanya bisa dicocokkan setelah Clova boot pertama kali (Dropbear membuat host key saat
  itu). Bila installer menampilkan pesan bahwa host key belum ada, cocokkan identitas lewat MAC unit.
- Sidik jari host key bisa berubah bila sistem di-*Fresh Install* ulang dari firmware pabrik.
