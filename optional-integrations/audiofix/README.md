# Optional Integration: Audiofix (anti-kresek suara AI)

Modul ini **bersifat opsional** dan tidak mengubah binary client (`clova-xiaozhi-v2`).
Ia memperbaiki suara AI yang **kresek-kresek**: awalnya bersih, lama-lama makin sering
terdengar kresek saat Clova bicara.

## Penyebab

Client memutar suara lewat:

```
aplay -B 100000 -F 20000 -R 1 -D plughw:0,0 -t raw -f S16_LE -r 48000 -c 2 -
```

dan menulis PCM tepat real-time (pumpLoop di `ogg_media.go`, lead ~20 ms). Dengan `-R 1`
ALSA mulai memutar begitu byte pertama datang, jadi cadangan buffer hanya ~20 ms.
Frame TTS yang telat sedikit saja (jitter Wi-Fi / server) membuat buffer ALSA kosong
(**underrun**), dan itulah bunyi kresek.

## Perbaikan

1. **Wrapper `aplay`** (`/usr/bin/aplay` di firmware sudah berupa script pembungkus).
   Hanya untuk speaker `plughw:0,0`: `-R` jadi 40 ms dan `-B` 200 ms, serta `-q` dibuang
   supaya underrun tercatat di `/tmp/aplay-audiofix.log`. Perangkat lain (mis. Bluetooth) tidak disentuh.
2. **`pcmfill`** (Go, statik arm64) duduk di antara client dan `aplay`. Ia memperkirakan isi
   buffer ALSA. Kalau data suara telat dan buffer hampir kosong, ia menyisipkan hening digital
   di batas frame, sehingga speaker tidak pernah kehabisan data. Audio asli diteruskan utuh
   dan berurutan (diuji di `pcmfill/test_pcmfill.py`).

### Hasil di Clova ON+ (RC6 client, Wi-Fi rumah dengan packet loss)

| Versi | Underrun per sesi tanya-jawab |
|---|---|
| Asli (`-R 1`) | sering, terdengar terus-menerus |
| Wrapper saja (40 ms / 200 ms) | berkurang, log masih mencatat 7-162 ms |
| Wrapper + `pcmfill` | **0 underrun**; 1-2 celah per jawaban (31-61 ms) diisi hening |

Konsekuensi: jawaban mulai ~40 ms lebih lambat.

## Pemasangan

Butuh akses SSH ke Clova (Windows Installer -> **Configure SSH Access** dengan public key Anda)
dan Go 1.22+ untuk build `pcmfill`.

```bash
cd optional-integrations/audiofix
./pcmfill/build.sh                                # hasil: pcmfill/pcmfill-arm64
KEY=~/.ssh/id_ed25519 ./deploy.sh <ip-clova> install
```

| Perintah | Fungsi |
|---|---|
| `./deploy.sh <ip> install` | pasang (wrapper asli dibackup ke `/usr/bin/aplay.orig-wrapper`) |
| `./deploy.sh <ip> status` | cek terpasang + jumlah underrun |
| `./deploy.sh <ip> log` | 40 baris log terakhir |
| `./deploy.sh <ip> rollback` | kembalikan wrapper asli dan hapus `pcmfill` |

Tanpa `pcmfill/pcmfill-arm64`, `install` hanya memasang wrapper.
Berlaku pada suara berikutnya, tanpa restart.

## Setelan

- `/etc/xiaozhi/audiofix.conf`: `START_US=40000`, `BUFFER_US=200000`, `PCMFILL=1`
  (naikkan `START_US` ke `60000` kalau masih kresek; `PCMFILL=0` untuk bypass).
- Matikan sementara: `touch /etc/xiaozhi/audiofix.off`.
- "Update Firmware" dari installer bisa menimpa `/usr/bin/aplay`; pasang ulang sesudahnya.

## Catatan untuk maintainer

Perbaikan permanen paling bersih ada di client: ganti `-R 1` dengan start threshold
~40 ms dan isi hening saat antrean AI kosong di pumpLoop. Modul ini mencapai efek yang
sama tanpa membangun ulang client.
