# SSH Clova ON+ dari Windows, Linux dan Termux

Configure SSH Access dapat digunakan tanpa Fresh Install. Gunakan public key milik Anda. Fresh Install RC6 lulus pada satu unit dengan penanda 1.1939.33. Update Tier 4 dan Restore Firmware dari Backup belum diuji secara fisik pada RC6.

SSH maintenance bersifat opsional dan mati saat Fresh Install dengan pengaturan standar. Aktivasi suara Dewi tidak memerlukan SSH. Panduan ini untuk akses LAN setelah boot normal. Sambungan USB sementara milik installer terpisah.

## 1. Buat kunci di perangkat yang akan dipakai untuk masuk

Pilih satu platform. Gunakan frasa sandi dan simpan kunci privat di perangkat tersebut. Jika nama berkas sudah ada, jangan timpa. Gunakan pasangan lama yang Anda kuasai atau pilih nama lain.

### Windows 10/11, PowerShell

Pastikan OpenSSH Client tersedia melalui Optional Features.

~~~powershell
Get-Command ssh, ssh-keygen
New-Item -ItemType Directory -Force "$HOME\.ssh" | Out-Null
ssh-keygen -t ed25519 -f "$HOME\.ssh\clova_ed25519"
Get-Content "$HOME\.ssh\clova_ed25519.pub"
~~~

### Linux

Di Debian atau Ubuntu, bila diperlukan jalankan sudo apt install openssh-client. Kemudian jalankan langkah berikut.

~~~sh
mkdir -p ~/.ssh
chmod 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
~~~

### Android, Termux

~~~sh
pkg install openssh
mkdir -p ~/.ssh
chmod 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/clova_ed25519
cat ~/.ssh/clova_ed25519.pub
~~~

Simpan file privat di direktori home Termux. Untuk memindahkan kunci publik saja ke Windows, gunakan termux-setup-storage jika diperlukan, kemudian jalankan perintah berikut.

~~~sh
cp ~/.ssh/clova_ed25519.pub ~/storage/downloads/
~~~

## 2. Daftarkan public key melalui Windows Installer

Untuk unit Xiaozhi yang sudah berjalan, cara paling langsung adalah mode **Configure SSH Access**: hanya berkas SSH yang diubah, tanpa reflash dan tanpa menyentuh Wi-Fi atau aktivasi. Fresh Install dan Konfigurasi saja juga menerima public key yang sama, tetapi keduanya mengganti lebih banyak hal. Lihat [panduan SSH mode USB](docs/SSH-GUIDE-ID.md).

1. Pilih **Configure SSH Access**, atau Fresh Install hanya untuk firmware pabrik yang kompatibel. Untuk unit Xiaozhi yang sudah berjalan lewat Konfigurasi saja, periksa ulang Wi-Fi, OTA, wake word serta integrasi sebelum menyimpan. Update Firmware mempertahankan kunci yang sudah ada.
2. Isi kolom **SSH Maintenance (Ed25519 .pub)** dengan berkas `.pub` (satu baris yang diawali ssh-ed25519). Untuk mode SSH saja, kosongkan kolom berarti mencabut akses. Jika memakai Linux atau Termux, salin hanya file .pub ke PC Windows. Jangan memilih kunci privat.
3. Installer menerima satu public key dan mengganti isi authorized_keys saat dikonfigurasi. Mendaftarkan kunci baru dapat memutus akses kunci sebelumnya. Jangan menyalin private key ke perangkat lain untuk mengatasinya.
4. Setelah boot normal, lihat alamat IP speaker di daftar DHCP router. Cocokkan unit. Gunakan Wi-Fi tepercaya dan jangan teruskan port 22 dari internet.

## 3. Masuk dari terminal

Ganti alamat contoh 192.0.2.10 dengan IP LAN unit Anda. Saat koneksi pertama, cocokkan fingerprint host dengan catatan tepercaya dari unit yang sama. Jika tidak dapat memastikan identitas, berhenti. Jangan mengabaikan peringatan host key berubah.

Windows PowerShell

~~~powershell
ssh -o IdentitiesOnly=yes -i "$HOME\.ssh\clova_ed25519" root@192.0.2.10
~~~

Linux atau Termux

~~~sh
ssh -o IdentitiesOnly=yes -i ~/.ssh/clova_ed25519 root@192.0.2.10
~~~

Setelah masuk, pemeriksaan berikut hanya membaca versi dan waktu aktif.

~~~sh
cat /etc/clova-release
uptime
exit
~~~

**Masalah umum**

- Permission denied (publickey) biasanya berarti file .pub yang terdaftar berbeda. Periksa pasangan kunci dan pastikan memakai akun root.
- Connection refused dapat berarti SSH belum diaktifkan. Timeout dapat berarti alamat berubah, isolasi Wi-Fi aktif atau speaker masih boot.
- Diagnostik LAN bawaan installer belum mendukung kunci privat dengan frasa sandi dan belum memverifikasi fingerprint host. Gunakan terminal OpenSSH untuk akses yang terverifikasi. Jangan hilangkan frasa sandi demi diagnostik.
- Jika tidak dibutuhkan lagi, cabut SSH lewat mode Configure SSH Access dengan mengosongkan kolom kunci (atau lewat Konfigurasi saja dengan memeriksa kembali seluruh isian). Jangan membagikan file privat, arsip backup, kode aktivasi atau log mentah.

Panduan lengkap, termasuk pencabutan kunci dan diagnosa kegagalan host key, ada di [Panduan SSH mode USB](docs/SSH-GUIDE-ID.md).
