# Prosedur Interaktif Pembuatan & Penggunaan Release Keystore APK Android (Di Luar Repo)

Dokumen ini memandu **owner** membuat **keystore rilis permanen** di luar repositori Git secara interaktif — **tanpa pernah menuliskan password di chat, command line, history shell, log CI, maupun berkas di dalam repositori.**

> **Peringatan Penting:**
> - **Jangan pernah** menyimpan file `.p12` / `.jks` / `.keystore` atau `*signing*.properties` di dalam folder repositori Git.
> - **Jangan pernah** menimpa keystore lama bila Anda sudah pernah merilis APK publik dengan keystore tersebut (kehilangan keystore berarti tidak bisa lagi merilis update in-place untuk pengguna publik).
> - Beralih dari build debug privat (`CN=Android Debug`) ke keystore rilis permanen ini memutus upgrade in-place dari APK debug lama (pengguna build debug cukup uninstall sekali lalu pasang APK release dan pairing ulang).

---

## Langkah 1 — Buat Direktori Keystore Aman di Luar Repositori

### Linux / WSL
```bash
mkdir -p "$HOME/.clova-release-keys"
chmod 700 "$HOME/.clova-release-keys"
```

### Windows PowerShell
```powershell
$KeyDir = "$env:USERPROFILE\.clova-release-keys"
New-Item -ItemType Directory -Force -Path $KeyDir | Out-Null
icacls $KeyDir /inheritance:r /grant:r "$($env:USERNAME):(OI)(CI)F"
```

---

## Langkah 2 — Buat Keystore Permanen Secara Interaktif (`keytool`)

Jalankan perintah berikut **tanpa argumen `-storepass` / `-keypass`** agar `keytool` meminta password secara interaktif dan tersembunyi di terminal Anda:

### Linux / WSL
```bash
# Pastikan file belum ada agar tidak menimpa key lama!
test ! -e "$HOME/.clova-release-keys/clova-genius-public-release.p12" && \
keytool -genkeypair \
  -storetype PKCS12 \
  -keystore "$HOME/.clova-release-keys/clova-genius-public-release.p12" \
  -alias clova-public-release \
  -keyalg RSA \
  -keysize 4096 \
  -sigalg SHA256withRSA \
  -validity 10000
chmod 600 "$HOME/.clova-release-keys/clova-genius-public-release.p12"
```

### Windows PowerShell (menggunakan JBR Android Studio)
```powershell
$Keytool = "C:\Program Files\Android\Android Studio\jbr\bin\keytool.exe"
$Keystore = "$env:USERPROFILE\.clova-release-keys\clova-genius-public-release.p12"
if (Test-Path $Keystore) { throw "ABORT: Keystore sudah ada! Jangan menimpa key lama." }

& $Keytool -genkeypair `
  -storetype PKCS12 `
  -keystore $Keystore `
  -alias clova-public-release `
  -keyalg RSA `
  -keysize 4096 `
  -sigalg SHA256withRSA `
  -validity 10000
```

Saat diminta secara interaktif oleh `keytool`:
- Masukkan passphrase kuat (minimal 20+ karakter acak, simpan langsung di Password Manager terenkripsi Anda).
- Isi identitas sertifikat publik (CN / Organization / Country, mis. `CN=Clova Genius Release`, `O=Clova Genius Community`, `C=ID` — **hindari data pribadi sensitif**).

---

## Langkah 3 — Catat Fingerprint Publik (Aman Dibagikan) & Backup Offline Terenkripsi

1. **Verifikasi & catat SHA-256 sertifikat publik** (hanya output `SHA256:` yang dicatat ke release notes — **bukan** private key):
   ```bash
   keytool -list -v -keystore "$HOME/.clova-release-keys/clova-genius-public-release.p12" -alias clova-public-release | grep -E "Owner:|Valid from:|SHA256:"
   ```
2. **Backup aman (wajib minimal 2 lokasi offline terpisah):**
   - Salin `clova-genius-public-release.p12` ke **USB/drive terenkripsi offline** (BitLocker / VeraCrypt / 7z AES-256) dan simpan arsip terenkripsi kedua di lokasi aman terpisah.
   - Simpan passphrase keystore di **Password Manager** terpisah dari file `.p12`.
   - Verifikasi integritas salinan backup:
     ```powershell
     Get-FileHash "$env:USERPROFILE\.clova-release-keys\clova-genius-public-release.p12" -Algorithm SHA256
     ```

---

## Langkah 4 — Build & Tandatangani `ClovaGenius-v1.5.1-Public.apk` Tanpa Password di Disk/History

`android-app/app/build.gradle.kts` membaca konfigurasi signing dari variabel lingkungan di memori proses saja (atau berkas properties eksternal di luar repo via `CLOVA_SIGNING_PROPERTIES`).

### Opsi A (Paling Aman — Password Hanya di Memori PowerShell, 0 Plaintext di Disk)
```powershell
$env:JAVA_HOME = "C:\Program Files\Android\Android Studio\jbr"
$env:ANDROID_HOME = "D:\Android\Sdk"
$env:CLOVA_RELEASE_STORE_FILE = "$env:USERPROFILE\.clova-release-keys\clova-genius-public-release.p12"
$env:CLOVA_RELEASE_KEY_ALIAS  = "clova-public-release"

$sp = Read-Host "Masukkan Store Password (tersembunyi)" -AsSecureString
$kp = Read-Host "Masukkan Key Password (Enter jika sama)" -AsSecureString
$bstrS = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($sp)
$env:CLOVA_RELEASE_STORE_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringAuto($bstrS)
[Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstrS)
if ($kp.Length -gt 0) {
  $bstrK = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($kp)
  $env:CLOVA_RELEASE_KEY_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringAuto($bstrK)
  [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstrK)
} else {
  $env:CLOVA_RELEASE_KEY_PASSWORD = $env:CLOVA_RELEASE_STORE_PASSWORD
}

try {
  .\gradlew.bat testDebugUnitTest lintVitalRelease assembleRelease --no-daemon
} finally {
  # Bersihkan variabel sensitif dari memori sesi segera setelah build
  Remove-Item Env:CLOVA_RELEASE_STORE_PASSWORD, Env:CLOVA_RELEASE_KEY_PASSWORD -ErrorAction SilentlyContinue
}
```

### Langkah 5 — Verifikasi Wajib Sebelum Memasukkan ke Paket Rilis
```bash
apksigner verify --verbose --print-certs app/build/outputs/apk/release/app-release.apk
aapt dump badging app/build/outputs/apk/release/app-release.apk | grep -E "^package:|application-debuggable"
```
Pastikan:
1. `apksigner` menampilkan **`Verified using v1 scheme ... true`** & **`v2 scheme ... true`** dengan **CN sertifikat rilis Anda** (BUKAN `CN=Android Debug`).
2. `aapt dump badging` **TIDAK** menampilkan `application-debuggable`.
3. `versionCode='5'`, `versionName='1.5.1-public'`.
4. Salin `app-release.apk` menjadi `android/ClovaGenius-v1.5.1-Public.apk` pada paket rilis lalu regenerasi `SHA256SUMS.txt`.
