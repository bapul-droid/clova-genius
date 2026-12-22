# Panduan Recovery & Restore Firmware dari Backup Clova ON+

## Jaminan Keamanan Partisi NAND

Clova ON+ (`NL-S300KRL` / Amlogic A113X `axg_s420_v03`) memiliki 4 partisi NAND:

| Partisi | Ukuran | Nama | Status pada Installer |
|---|---:|---|---|
| `mtd0` | 20 MiB (`0x01400000`) | `bootloader_boot_ro` | **TIDAK PERNAH DITULIS** (dilindungi) |
| `mtd1` | 112 MiB (`0x07000000`) | `system` (UBIFS `ubi0_0`) | Satu-satunya partisi target Flash / Update / Restore |
| `mtd2` | 1 MiB (`0x00100000`) | `nv_ro` | **TIDAK PERNAH DITULIS** (dilindungi) |
| `mtd3` | 123 MiB (`0x07b00000`) | `bkupgrade_ro` | **TIDAK PERNAH DITULIS** (dilindungi) |

Karena bootloader (`mtd0`) dan U-Boot USB Burn Mode (`1B8E:C003`) tidak pernah dimodifikasi, Clova ON+ selalu dapat masuk kembali ke mode RAM Boot melalui USB untuk dipulihkan kapan saja.

## Proteksi Backend Wajib, Audit `ubiattach` & Backup Lengkap `mtd0..mtd3`

- **Audit Penulisan NAND pada `ubiattach`**:
  - Di kernel Linux, perintah `ubiattach -m 1` pada `/dev/mtd1` melampirkan UBI dalam mode RW dan menyalakan thread latar belakang `ubi_bgt0d` yang dapat melakukan scrubbing/erase PEB korup atau bitflip **bahkan ketika UBIFS hanya di-mount `-o ro`**.
  - Oleh karena itu, **`Test RAM Boot Only`** sekarang **TIDAK PERNAH memanggil `ubiattach`**. Pengujian berjalan 100% melalui `/tmp/clova-nand-tool audit` yang membuka `/dev/mtd0ro..mtd3ro` secara ketat dengan `O_RDONLY` (kernel menghapus flag `MTD_WRITEABLE` pada minor ganjil `/dev/mtd*ro`), memindai seluruh bad block, statistik ECC, dan header `UBI#`/`UBI!` dengan **jaminan 0 byte penulisan NAND**.
- **Backup Lengkap `Backup Original Saja` (10 File Terverifikasi SHA256)**:
  - **Tahap 1 (100% `O_RDONLY`, sebelum `ubiattach`)**: Menyimpan 8 image pabrik utuh (ukuran diverifikasi eksak hingga byte) + laporan bad block & ECC `nand-audit.txt`:
    - `mtd0-ecc.bin` (`20.971.520 B`) & `mtd0-raw-oob.bin` (`21.626.880 B`)
    - `mtd1-ecc.bin` (`117.440.512 B`) & `mtd1-raw-oob.bin` (`121.110.528 B`)
    - `mtd2-ecc.bin` (`1.048.576 B`) & `mtd2-raw-oob.bin` (`1.081.344 B`)
    - `mtd3-ecc.bin` (`128.974.848 B`) & `mtd3-raw-oob.bin` (`133.005.312 B`)
  - **Tahap 2 (setelah 8 image aman di PC)**: Menyimpan `mtd1-system-backup.tar.gz` (untuk restore cepat UBIFS lewat Windows Installer) + `user-config-checkpoint.tar.gz`.
  - **Tahap 3**: Memverifikasi ulang seluruh **10/10 file** di disk PC terhadap `SHA256SUMS.txt`.
- **Backup Wajib Terkunci di Backend**:
  - `Fresh Install` secara teknis **diblokir di backend** apabila ruang penyimpanan `< 250 MiB`, backup original gagal, atau verifikasi `SHA256SUMS.txt` tidak lulus.
  - `Update Firmware` secara teknis **diblokir di backend** apabila checkpoint firmware (`mtd1-system-backup.tar.gz`) dan checkpoint konfigurasi pengguna (`user-config-checkpoint.tar.gz`) belum tersimpan dan terverifikasi `SHA256SUMS.txt` di PC.

## Cara Restore Firmware dari Backup dari Windows Installer

> **Catatan:** Mengembalikan firmware dan konfigurasi sesuai backup yang dipilih, bukan selalu firmware asli pabrik.

1. Dengan adaptor daya tercabut, colokkan kabel USB **data** dari Clova ON+ langsung ke port USB-A PC (hindari kabel C-to-C langsung). Tidak perlu menahan Mute/Action.
2. Jalankan `ClovaXiaozhiInstaller.exe` (klik **Yes** pada prompt UAC Administrator).
3. Pastikan status USB menampilkan **`Clova U-Boot (1B8E:C003) — Siap (WinUSB)`**.
4. Pilih mode operasi: **`Restore Firmware dari Backup (Kembalikan mtd1 dari folder backup terverifikasi SHA256)`**.
5. Pada kolom **Folder Backup / Restore**, klik **`Pilih...`** lalu pilih folder backup Anda (contoh: `backups\clova-backup-20261210-120000` yang berisi `mtd1-system-backup.tar.gz` dan `SHA256SUMS.txt`).
6. Klik **`MULAI PROSES`** dan konfirmasi.
7. Installer akan:
   - Memverifikasi `SHA256SUMS.txt` backup di disk PC sebelum menyentuh NAND.
   - Memboot RAM Linux 6.12.32 via WinUSB + RNDIS.
   - Memverifikasi model hardware AXG & layout `mtd0..mtd3`.
   - Menghapus `mtd1` (`ubi0_0`) dan mengekstrak ulang `mtd1-system-backup.tar.gz`.
   - Menjalankan `sync`, `umount`, `ubidetach`, dan reboot otomatis.

## Troubleshooting Umum di Windows 10/11

- **Clova tidak masuk U-Boot (`1B8E:C003`)**:
  - Gunakan kabel **USB-A** atau adaptor USB-A ke USB-C (kabel C-to-C sering tidak memicu deteksi OTG pada Clova ON+).
  - Pastikan adaptor daya Clova tercabut. Saat installer menunggu U-Boot, cabut lalu colokkan kembali kabel USB data tanpa menahan tombol. Jika belum terdeteksi, coba kabel data atau port USB-A lain.
- **Status `Driver WinUSB belum terpasang`**:
  - Klik **`Install Driver USB (WinUSB)`** -> di Zadig pilih `Options -> List All Devices` -> pilih `GX-CHIP` / `WorldCup Device` (`1B8E:C003`) -> pastikan target driver **`WinUSB`** -> klik **`Install Driver`** / **`Replace Driver`**.
- **RAM Boot selesai tetapi SSH `192.168.77.1:22` timeout**:
  - Pastikan Windows Defender Firewall / antivirus tidak memblokir koneksi TCP keluar ke `192.168.77.1:22` pada adapter `Remote NDIS Compatible Device`.
  - Cek di Device Manager apakah `Remote NDIS Compatible Device` aktif (tanpa tanda seru kuning).
