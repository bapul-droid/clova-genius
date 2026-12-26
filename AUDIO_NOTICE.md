# Clova Genius — Audio Notice (Genius Voice — Gemini Fola)

> **STATUS DISTRIBUSI: INTERNAL LAB ONLY — MENUNGGU PENYELESAIAN AUDIT LISENSI**
> Aset audio suara **Fola** pada workspace eksperimen `clova-v151-genius-voice-lab` ini **TIDAK** didistribusikan untuk publik dan **TIDAK** dilisensikan di bawah MIT, CC0, atau lisensi open-source permisif lainnya.

## 1. Pemisahan Lisensi Aset
Repositori kode sumber Clova Genius menggunakan lisensi kode tersendiri (`LICENSE`), dan aset azan lokal (`assets/azan_regular.ogg`) didokumentasikan secara terpisah di `AZAN_AUDIO_LICENSE.txt` (CC0 1.0 Universal).

File audio notifikasi suara Indonesia yang dihasilkan melalui **Google AI Studio** menggunakan model **Gemini 3.8 Flash TTS** (suara bawaan **Fola**) **dikecualikan** dari lisensi kode sumber tersebut.

## 2. Provenance & Sumber Pembuatan
- **Platform:** Google AI Studio (tingkat gratis / Unpaid Services, tanpa aktivasi billing API berbayar).
- **Model:** Gemini 3.8 Flash TTS (`gemini-3.8-flash-tts`).
- **Suara:** Built-in preset voice `Fola`.
- **Bahasa:** Bahasa Indonesia (`id-ID`).
- **Bentuk aset:** Hanya file audio prarekaman offline (`.wav`, `.pcm`, `.raw`). Tidak menyertakan API key, model suara, bobot model, maupun layanan TTS online.
- **Manifest teknis:** Lihat `voice-lab/AUDIO_PROVENANCE_MANIFEST.json` untuk daftar lengkap file mentah, hash SHA-256, parameter DSP, dan file hasil olahan.

## 3. Pernyataan Non-Klaim & Batasan
- Clova Genius **tidak** mengklaim kepemilikan hak cipta eksklusif atas audio sintetis mentah yang dihasilkan oleh layanan Google.
- Dokumen ini **tidak** memberikan izin redistribusi publik, sublicensing, atau klaim lisensi MIT/CC0 atas file audio Fola sampai audit lisensi dinyatakan selesai dan dikonfirmasi oleh pemilik proyek.
- Proyek ini tidak berafiliasi dengan, disponsori oleh, atau didukung oleh Google maupun Gemini.

## 4. Watermark SynthID & Kepatuhan Kebijakan
- Audio yang dihasilkan oleh Gemini 3.8 Flash TTS menyertakan watermark imperceptible **SynthID**.
- Pipeline pemrosesan audio (`voice-lab/scripts/process_fola_voice.py`) hanya melakukan pemrosesan standar untuk kompatibilitas perangkat keras Clova (pemotongan klip, trim hening, normalisasi loudness, upsampling 24 kHz -> 48 kHz stereo S16LE).
- Pipeline **tidak** dirancang untuk dan **dilarang** digunakan untuk menghilangkan, menyamarkan, atau mengakali watermark SynthID maupun menyamarkan asal-usul konten sintetis AI.
- Penggunaan aset tunduk pada Google Terms of Service (`https://policies.google.com/terms`), Gemini API Additional Terms of Service (`https://aistudio.google.com/docs/terms`), dan Generative AI Prohibited Use Policy (`https://policies.google.com/terms/generative-ai/use-policy`).
