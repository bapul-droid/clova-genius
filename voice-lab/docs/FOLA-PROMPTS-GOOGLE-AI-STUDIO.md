# Daftar Teks Siap Generate — Genius Voice (Gemini 3.8 Flash TTS — Fola)

Gunakan **Google AI Studio** (tier gratis, **tanpa** aktivasi billing API berbayar):
- **Model:** `Gemini 3.8 Flash TTS` (`gemini-3.8-flash-tts`)
- **Voice:** `Fola` (built-in)
- **Style / Director's Notes (disarankan):**
  `Speak in clear, warm, friendly Indonesian with natural smart-speaker cadence, steady medium pace, clean articulation, and neutral studio tone without background noise.`
- **Simpan file WAV mentah** ke: `voice-lab/raw/<id>.wav` (atau 1 file batch per grup untuk dipisah otomatis oleh `process_fola_voice.py --split-batch`).

## A. Wajib — Inti Firmware (`clova-xiaozhi-v2` embedded PCM)

| ID File (`voice-lab/raw/`) | Target Output | Teks Bahasa Indonesia (Persis) | Catatan |
| --- | --- | --- | --- |
| `welcome.wav` | `startup_chime_and_welcome.pcm` | `Selamat datang. Perangkat siap digunakan.` | Akan digabung otomatis dengan chime startup MIT original (`chimeStartupPCM`) |
| `bt_active.wav` | `btvoice/bt_active.pcm` | `Mode Bluetooth aktif. Ponsel dapat terhubung.` | Diputar sebelum mixer dilepas ke BlueALSA |
| `bt_connected.wav` | `btvoice/bt_connected.pcm` | `Bluetooth terhubung.` | Diputar saat ponsel tersambung A2DP |
| `bt_disconnected.wav` | `btvoice/bt_disconnected.pcm` | `Bluetooth terputus.` | Diputar saat ponsel terputus A2DP (debounced) |
| `bt_exit.wav` | `btvoice/bt_exit.pcm` | `Kembali ke mode Xiaozhi.` | Diputar saat keluar Bluetooth via tombol (bukan self-tool Xiaozhi) |
| `act_lead.wav` | `actvoice/lead.pcm` | `Kode aktivasi Clova adalah` | Diikuti 6 digit kode OTA Xiaozhi |
| `pair_lead.wav` | `actvoice/pair_lead.pcm` | `Mode pairing aktif. Kode PIN Clova adalah` | Baru (opsional, lebih jelas dari chime-only saat tahan tombol O 2 detik) |
| `pair_success.wav` | `actvoice/pair_success.pcm` | `Perangkat berhasil terhubung.` | Opsional pengganti `chimeSuccessPCM()` saat Android pairing sukses |

## B. Wajib — Angka 0–9 (Single Master untuk Aktivasi, Pairing PIN & Hotspot Wi-Fi)

> Generate masing-masing angka dengan intonasi netral dan artikulasi tegas agar natural saat dirangkai menjadi 4 digit hotspot (`Clova-Setup-XXXX`) maupun 6 digit PIN/aktivasi.

| ID File (`voice-lab/raw/`) | Target Embedded & Wi-Fi | Teks Bahasa Indonesia |
| --- | --- | --- |
| `d0.wav` | `actvoice/d0.pcm` & `wifi-voice/0.wav` | `Nol.` |
| `d1.wav` | `actvoice/d1.pcm` & `wifi-voice/1.wav` | `Satu.` |
| `d2.wav` | `actvoice/d2.pcm` & `wifi-voice/2.wav` | `Dua.` |
| `d3.wav` | `actvoice/d3.pcm` & `wifi-voice/3.wav` | `Tiga.` |
| `d4.wav` | `actvoice/d4.pcm` & `wifi-voice/4.wav` | `Empat.` |
| `d5.wav` | `actvoice/d5.pcm` & `wifi-voice/5.wav` | `Lima.` |
| `d6.wav` | `actvoice/d6.pcm` & `wifi-voice/6.wav` | `Enam.` |
| `d7.wav` | `actvoice/d7.pcm` & `wifi-voice/7.wav` | `Tujuh.` |
| `d8.wav` | `actvoice/d8.pcm` & `wifi-voice/8.wav` | `Delapan.` |
| `d9.wav` | `actvoice/d9.pcm` & `wifi-voice/9.wav` | `Sembilan.` |

## C. Wajib — Offline Wi-Fi Setup Portal (`/opt/clova-wifi/voice/*.wav`)

| ID File (`voice-lab/raw/`) | Target Output | Teks Bahasa Indonesia (Persis) |
| --- | --- | --- |
| `wifi_start.wav` | `wifi-voice/start.wav` | `Pengaturan Wi-Fi aktif. Sambungkan ponsel ke jaringan Clova Setup. Empat angka terakhir nama hotspot adalah` |
| `wifi_retry.wav` | `wifi-voice/retry.wav` | `Koneksi belum berhasil. Sambungkan kembali ponsel ke jaringan Clova Setup yang sama, lalu periksa nama dan sandi Wi-Fi.` |
| `wifi_testing.wav` | `wifi-voice/testing.wav` | `Sedang menguji jaringan baru. Hotspot Clova akan terputus sementara.` |
| `wifi_saved.wav` | `wifi-voice/saved.wav` | `Jaringan Wi-Fi berhasil disimpan.` |
| `wifi_timeout.wav` | `wifi-voice/timeout.wav` | `Waktu pengaturan habis. Clova akan mencoba kembali jaringan tersimpan.` |
| `wifi_cancel.wav` | `wifi-voice/cancel.wav` | `Pengaturan dibatalkan. Clova akan mencoba kembali jaringan tersimpan.` |

## D. Opsional — Wake Ack & Idle Standby (`/opt/xiaozhi/sounds/`)

| ID File (`voice-lab/raw/`) | Target Output | Teks Bahasa Indonesia | Catatan |
| --- | --- | --- | --- |
| `greet.wav` | `sounds/greet.raw` | `Iya?` | Singkat (`< 0.5 detik`) agar respons wake-word tetap instan |
| `goodbye.wav` | `sounds/goodbye.raw` | `Oke, istirahat dulu ya. Kalau butuh apa-apa tinggal panggil aku.` | Diputar setelah idle follow-up 30 detik sebelum standby |

## Mode Batch Cepat (Jika Owner Ingin Generate Sekaligus per Grup)

Jika owner memilih generate angka `0–9` dalam satu file (`voice-lab/raw/batch_digits.wav`), masukkan teks berikut di Google AI Studio dengan jeda jelas:
```text
Nol. [long pause] Satu. [long pause] Dua. [long pause] Tiga. [long pause] Empat. [long pause] Lima. [long pause] Enam. [long pause] Tujuh. [long pause] Delapan. [long pause] Sembilan.
```
Lalu jalankan:
`python3 voice-lab/scripts/process_fola_voice.py --split-batch voice-lab/raw/batch_digits.wav --batch-names d0,d1,d2,d3,d4,d5,d6,d7,d8,d9`
