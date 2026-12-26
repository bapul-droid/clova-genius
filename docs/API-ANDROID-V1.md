# Clova Genius Local API v1 — Stage 7 Hybrid (TLS + Physical Pairing & Genius Chimes)

- **LAN Transport (Stage 7 Hardened):** **`https://<clova-ip>:18443`** (TLS 1.2+, per-device ECDSA P-256 self-signed cert, strict client SHA-256 DER fingerprint pinning). **Plaintext HTTP tidak pernah dibuka ke LAN**, dan aplikasi Android memblokir HTTP cleartext secara keras (`android:usesCleartextTraffic="false"` + larangan skema non-`https://`, anti-downgrade).
- **Loopback Admin:** `http://127.0.0.1:18080` (hanya loopback internal perangkat untuk watchdog/CLI; koneksi dari LAN ditolak).
- **UDP LAN Discovery:** port `:18081` (`CLOVA_DISCOVER_V1`), membalas metadata aman (`device_id`, `tls=true`, `tls_port=18443`, `tls_sha256`, `pair_window_active`, `pair_window_remaining_sec`). Karena UDP discovery tidak terautentikasi, fingerprint UDP diperlakukan **hanya sebagai petunjuk alamat**, bukan bukti kepercayaan final.
- **Arsitektur:** Local-First penuh tanpa server Genius; Xiaozhi & Genius V3 tetap opsional dan kompatibel.

---

## 1. Physical Pairing Activation (Mode A: PIN 6 Digit HMAC-SHA256 | Mode B: Physical Confirm Tombol O)

1. **Aktivasi Fisik:** Tahan tombol **`O`** pada Clova selama **`>= 2 detik`**.
2. Clova membuka jendela pairing **3 menit** (single-use), membangkitkan **6-digit PIN acak** (`crypto/rand`, tersimpan di RAM `/tmp/clova-mini-media-lab/pair-pin` dan tampil di Setup Portal `http://192.168.4.1`), menyalakan **LED biru**, dan memainkan **Genius Chime Pairing Ready**.
3. Aplikasi Android melakukan TLS handshake ke `https://<ip>:18443` dan **mengambil `observed_tls_sha256` langsung dari leaf certificate TLS**. Tersedia 2 mode verifikasi resmi pada `POST https://<ip>:18443/api/v1/auth/pair`:
   - **Mode A (PIN 6-Digit Channel-Bound HMAC-SHA256)**: Aplikasi tidak pernah mengirim PIN plaintext, melainkan menghitung `client_proof = HMAC-SHA256(PIN, "CLOVA_CLIENT_V2|" + observed_tls_sha256 + "|" + client_nonce)` dan mengirim `{"client_proof":"...","client_nonce":"...","tls_sha256":"<observed_tls_sha256>","client_name":"..."}`. Server membalas `server_proof` untuk verifikasi timbal-balik.
   - **Mode B (Konfirmasi Fisik Tombol O — Tanpa Ketik PIN)**: Aplikasi mengirim `{"physical_confirm":true,"tls_sha256":"<observed_tls_sha256>","client_name":"..."}` selama jendela fisik 3 menit aktif. Server memverifikasi bahwa `req.tls_sha256 == actual_tls_sha256` milik perangkat, rate limit aktif, dan jendela fisik masih terbuka. Jika ada MITM dengan sertifikat palsu, `observed_tls_sha256 != actual_tls_sha256` sehingga server langsung menolak **`403 Forbidden`**.
4. Jika valid, Clova menerbitkan **Bearer token unik 64-hex per client**, memainkan **Genius Chime Sukses**, mengembalikan LED ke `idle`, dan langsung **menutup jendela pairing** (single-use).
5. Hash token disimpan secara atomik (`fsync` + `rename`, mode `0600`) di `/etc/xiaozhi/api-auth.json` (atau `/tmp/clova-mini-media-lab/api-auth.json` saat mode RAM-only).
6. Di luar jendela pairing fisik, `POST /api/v1/auth/pair` otomatis ditolak **`403 Forbidden`**. Percobaan salah dibatasi 5x/menit (**`429 Too Many Requests`**).

---

## 2. Daftar Endpoint API v1 (Ringkas)

| Kategori | Method & Path | Auth LAN | Keterangan |
| --- | --- | --- | --- |
| Discovery | `GET /api/v1/discovery/info` | Publik (TLS) | Identitas perangkat, `tls_sha256`, `physical_confirm_supported`, status jendela pairing (0 kredensial). |
| Auth | `POST /api/v1/auth/pair` | Publik (TLS, window fisik + rate limit) | Tukar konfirmasi fisik Tombol O (`physical_confirm: true`) atau 6-digit PIN HMAC-SHA256 → token Bearer 64-hex unik per client. |
| Auth | `GET /api/v1/auth/verify` | Bearer (TLS) | Validasi token & status online. |
| Auth | `POST /api/v1/auth/revoke` | Bearer (TLS) | Cabut token client. |
| Auth | `POST /api/v1/auth/pair-window` | Bearer / Loopback | Buka jendela pairing 3 menit (+ opsional Genius Chime). `pair_pin` hanya dikembalikan ke loopback `127.0.0.1`, **tidak pernah ke LAN**. |
| Auth | `POST /api/v1/auth/rotate-pin` | Bearer / Loopback | Rotasi PIN pairing. `pair_pin` hanya dikembalikan ke loopback `127.0.0.1`, **tidak pernah ke LAN**. |
| Auth | `GET /api/v1/auth/info` | **Loopback Only** | 403 dari LAN. |
| Status | `GET /api/v1/status` | Bearer (TLS) | Status AI, `pending_activation_code` (jika belum aktivasi), media, `now_playing`, queue, EQ, gain, RAM/CPU/Uptime/Wi-Fi/Health. |
| Transport | `POST /api/v1/media/{play-yt,play-radio,pause,resume,stop}` | Bearer (TLS) | Kontrol playback native on-demand. |
| Queue | `GET /api/v1/queue`, `POST /api/v1/queue/{add,next,prev,jump,remove,clear,mode}` | Bearer (TLS) | Antrean, auto-next, shuffle, repeat `off/one/all`. |
| Library | `GET /api/v1/youtube/search?q=&limit=`, `GET /api/v1/radio/stations` | Bearer (TLS) | Pencarian YouTube on-demand & 23 Radio Indonesia. |
| Library | `GET/POST /api/v1/playlists*`, `/api/v1/favorites*`, `/api/v1/history*` | Bearer (TLS) | Playlist lokal, favorites lagu/radio, history (metadata-only, debounced NAND). |
| Audio Studio | `POST /api/v1/volume`, `GET/POST /api/v1/eq`, `GET/POST /api/v1/audio/gain` | Bearer (TLS) | Volume, 6 preset EQ + Custom, Media/Assistant Gain, Loudness Norm (debounced NAND). |
| Device | `POST /api/v1/bt` | Bearer (TLS) | Bluetooth Speaker ON/OFF. |

---

## 3. Persistensi NAND Atomik & Minimalisasi Flash Wear

| File (`/etc/xiaozhi/` di NAND, `/tmp/clova-mini-media-lab/` saat `CLOVA_RAM_ONLY=1`) | Isi | Mekanisme Tulis |
| --- | --- | --- |
| `audio-state.json` | EQ preset/bands + Media/Assistant Gain + Loudness Norm | Debounce 3 detik + content-hash dedup + atomic `tmp->fsync->rename` + flush saat `SIGTERM` |
| `library.json` | Playlists, Favorites, History (metadata-only, 0 file audio, 0 URL `googlevideo.com`) | Debounce 3 detik + content-hash dedup + atomic `tmp->fsync->rename` + flush saat `SIGTERM` |
| `api-auth.json` (`0600`) | Token pairing unik per client | Immediate atomic `tmp->fsync->rename` |
| `local-api-tls.{crt,key}` (`0644`/`0600`) | Sertifikat TLS ECDSA P-256 unik per perangkat | Dibuat sekali saat boot pertama, dipakai ulang setiap reboot (0 churn) |
| `/tmp/clova-mini-media-lab/{eq.conf,heartbeat,pair-pin}` | IPC Bluetooth LADSPA, watchdog, PIN sementara | **Selalu di RAM (`/tmp/`), 0 write ke NAND** |
