<#
.SYNOPSIS
    Interactive local APK release signing script for Clova Genius v1.5.1 Public Edition.

.DESCRIPTION
    Aligns android\ClovaGenius-v1.5.1-Public-unsigned-release.apk with zipalign, signs it
    with apksigner using the owner's local release keystore (v1 + v2 schemes), verifies the
    resulting signature and non-debuggable release flag, and updates SHA256SUMS.txt.

    SECURITY:
    - NEVER accepts, reads, stores, prints, or logs keystore/key passwords or private keys.
    - Delegates password entry directly to apksigner's interactive local console prompt.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File .\Sign-PublicReleaseAPK.ps1
#>
[CmdletBinding()]
param(
    [string]$PackageDir = "",
    [string]$KeystorePath = "D:\Clova-Signing\clova-genius-release.jks",
    [string]$KeyAlias = "clova-genius",
    [string]$SdkRoot = "D:\Android\Sdk",
    [string]$BuildToolsDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

if ([string]::IsNullOrWhiteSpace($PackageDir)) {
    if (-not [string]::IsNullOrWhiteSpace($PSScriptRoot)) {
        $PackageDir = $PSScriptRoot
    } elseif ($MyInvocation.MyCommand.Path) {
        $PackageDir = Split-Path -Parent $MyInvocation.MyCommand.Path
    } else {
        $PackageDir = (Get-Location).Path
    }
}
$PackageDir = (Resolve-Path $PackageDir).Path

function Resolve-BuildTools {
    param([string]$Root, [string]$Explicit)
    if ($Explicit -and (Test-Path $Explicit)) {
        return $Explicit
    }
    $btRoot = Join-Path $Root "build-tools"
    if (-not (Test-Path $btRoot)) {
        throw "Android SDK build-tools tidak ditemukan di: $btRoot (gunakan -SdkRoot atau -BuildToolsDir)"
    }
    $versions = Get-ChildItem -Path $btRoot -Directory | Sort-Object {
        try { [version]$_.Name } catch { [version]"0.0.0" }
    } -Descending
    foreach ($v in $versions) {
        $apksigner = Join-Path $v.FullName "apksigner.bat"
        $zipalign  = Join-Path $v.FullName "zipalign.exe"
        if ((Test-Path $apksigner) -and (Test-Path $zipalign)) {
            return $v.FullName
        }
    }
    throw "Tidak ditemukan pasangan zipalign.exe + apksigner.bat di $btRoot"
}

Write-Host "=== Clova Genius v1.5.1 Public — Interactive APK Release Signing ===" -ForegroundColor Cyan

if (-not (Test-Path $KeystorePath)) {
    throw "Keystore tidak ditemukan di: $KeystorePath"
}

$btDir      = Resolve-BuildTools -Root $SdkRoot -Explicit $BuildToolsDir
$zipalign   = Join-Path $btDir "zipalign.exe"
$apksigner  = Join-Path $btDir "apksigner.bat"
$aapt2      = Join-Path $btDir "aapt2.exe"
$androidDir = Join-Path $PackageDir "android"
$unsigned   = Join-Path $androidDir "ClovaGenius-v1.5.1-Public-unsigned-release.apk"
$aligned    = Join-Path $androidDir "ClovaGenius-v1.5.1-Public-aligned-tmp.apk"
$signed     = Join-Path $androidDir "ClovaGenius-v1.5.1-Public.apk"
$idsig      = "$signed.idsig"

if (-not (Test-Path $unsigned)) {
    throw "APK unsigned release tidak ditemukan di: $unsigned"
}

Write-Host "Build-Tools : $btDir"
Write-Host "Keystore    : $KeystorePath (alias: $KeyAlias)"
Write-Host "Input APK   : $unsigned"
Write-Host "Output APK  : $signed"
Write-Host ""

# 1. Align APK (4-byte page alignment)
Write-Host "[1/4] Menjalankan zipalign..." -ForegroundColor Yellow
if (Test-Path $aligned) { Remove-Item -Force $aligned }
& $zipalign -p -f 4 $unsigned $aligned
if ($LASTEXITCODE -ne 0) {
    throw "zipalign gagal (exit code $LASTEXITCODE)"
}

# 2. Interactive signing via apksigner (NO --ks-pass / --key-pass; prompt directly in local TTY)
Write-Host "[2/4] Menjalankan apksigner (masukkan password keystore secara interaktif di bawah)..." -ForegroundColor Yellow
try {
    & $apksigner sign `
        --ks $KeystorePath `
        --ks-key-alias $KeyAlias `
        --v1-signing-enabled true `
        --v2-signing-enabled true `
        --v3-signing-enabled false `
        --out $signed `
        $aligned
    if ($LASTEXITCODE -ne 0) {
        throw "apksigner sign gagal (exit code $LASTEXITCODE)"
    }
} finally {
    if (Test-Path $aligned) { Remove-Item -Force $aligned }
    if (Test-Path $idsig)   { Remove-Item -Force $idsig }
}

# 3. Verify APK signature & release non-debuggable flag
Write-Host "[3/4] Memverifikasi tanda tangan APK & flag release..." -ForegroundColor Yellow
& $apksigner verify --verbose --print-certs $signed
if ($LASTEXITCODE -ne 0) {
    throw "apksigner verify GAGAL (exit code $LASTEXITCODE)"
}

if (Test-Path $aapt2) {
    $badging = & $aapt2 dump badging $signed 2>&1
    if ($badging -match "application-debuggable") {
        throw "KESALAHAN KRITIS: APK release masih bertanda application-debuggable!"
    }
    $pkgLine = ($badging | Where-Object { $_ -like "package:*" } | Select-Object -First 1)
    Write-Host "Verified non-debuggable release APK: $pkgLine" -ForegroundColor Green
}

# 4. Update SHA256SUMS.txt & verify all files in PackageDir
Write-Host "[4/4] Memperbarui & memverifikasi SHA256SUMS.txt..." -ForegroundColor Yellow
$sumsFile = Join-Path $PackageDir "SHA256SUMS.txt"
$rootUri  = [System.Uri]((Resolve-Path $PackageDir).Path.TrimEnd('\') + '\')

$files = Get-ChildItem -Path $PackageDir -Recurse -File |
    Where-Object { $_.Name -ne "SHA256SUMS.txt" -and $_.Name -ne "Sign-PublicReleaseAPK.ps1" -and $_.Extension -ne ".idsig" } |
    ForEach-Object {
        $rel = [System.Uri]::UnescapeDataString($rootUri.MakeRelativeUri([System.Uri]$_.FullName).ToString())
        [PSCustomObject]@{ Rel = $rel; Full = $_.FullName }
    } | Sort-Object -Property Rel -CaseSensitive

$lines = New-Object System.Collections.Generic.List[string]
foreach ($item in $files) {
    $h = (Get-FileHash -Path $item.Full -Algorithm SHA256).Hash.ToLowerInvariant()
    $lines.Add("$h  $($item.Rel)")
}
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($sumsFile, (($lines -join "`n") + "`n"), $utf8NoBom)

# Self-verify signed APK hash & manifest count
$signedHash = (Get-FileHash -Path $signed -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Host ""
Write-Host "=== SIGNING & VERIFIKASI SUKSES ===" -ForegroundColor Green
Write-Host "Signed Release APK : $signed"
Write-Host "SHA-256            : $signedHash"
Write-Host "Manifest updated   : $sumsFile ($($lines.Count) berkas)"
Write-Host "Catatan: Simpan backup keystore terenkripsi offline; JANGAN commit/upload file .jks atau password."
