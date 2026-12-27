$ErrorActionPreference = "Stop"
$Dir = Split-Path -Parent $MyInvocation.MyCommand.Path
$ExePath = Join-Path $Dir "TempMailOTP.exe"

$Repo = "hyxfv/TempMailOTP"
$ReleaseUrl = "https://github.com/$Repo/releases/latest/download/TempMailOTP.exe"

if (Test-Path $ExePath) {
    exit 0
}

# 1. Download prebuilt .exe from GitHub Releases (~2 seconds, zero Go installation needed)
try {
    Write-Host "[Setup] Downloading latest release from GitHub..." -ForegroundColor Cyan
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    Invoke-WebRequest -Uri $ReleaseUrl -OutFile $ExePath -UseBasicParsing
    if ((Test-Path $ExePath) -and ((Get-Item $ExePath).Length -gt 100000)) {
        Write-Host "[Setup] Ready!" -ForegroundColor Green
        exit 0
    }
    Remove-Item $ExePath -ErrorAction SilentlyContinue
} catch {
    Write-Host "[Setup] Release binary not published yet, checking for local Go compiler..." -ForegroundColor Yellow
}

# 2. Fallback: compile locally only if Go is already installed
if (Get-Command "go" -ErrorAction SilentlyContinue) {
    Set-Location $Dir
    Write-Host "[Setup] Compiling TempMailOTP.exe from source..." -ForegroundColor Cyan
    go build -trimpath -ldflags="-s -w" -o "TempMailOTP.exe" .
    if ($LASTEXITCODE -eq 0 -and (Test-Path $ExePath)) {
        Write-Host "[Setup] Build completed!" -ForegroundColor Green
        exit 0
    }
}

throw "No prebuilt release found on GitHub yet and Go is not installed locally. Push a tag (e.g., v1.0.0) to trigger the GitHub Actions release build."
