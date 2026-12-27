<div align="center">

# TempMail OTP

> Local disposable email generator, temporary inbox client, and live OTP receiver in pure Go — featuring multi-provider fallback (`mail.tm`, `mail.gw`, `guerrillamail.com`, `1secmail.com`), minimal web UI, automatic clipboard copy, and zero external dependencies.

[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?style=flat&logo=go&logoColor=white)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-eab308?style=flat)](LICENSE)
[![Dependencies](https://img.shields.io/badge/Dependencies-Zero%20(Pure%20Stdlib)-22c55e?style=flat)](#)
[![Platform](https://img.shields.io/badge/Platform-Windows-0284c7?style=flat)](#)
[![Release](https://img.shields.io/github/v/release/hyxfv/TempMailOTP?style=flat&color=10b981)](https://github.com/hyxfv/TempMailOTP/releases)

</div>

---

## Highlights

- **Multi-Provider Disposable Email & Fallback:** Automatically generates instant temporary email addresses across `mail.tm`, `mail.gw`, `guerrillamail.com`, and `1secmail.com` with browser headers so address creation stays resilient.
- **Live OTP Extraction & Auto-Copy:** Polls incoming emails in the background, detects 4–8 digit verification codes using context-aware regex, highlights them as clickable badges, and copies them straight to your clipboard.
- **Zero Go Installation Required for Users:** Users simply download `TempMailOTP.exe` from [Releases](https://github.com/hyxfv/TempMailOTP/releases) or double-click `run.bat`, which automatically fetches the prebuilt binary in ~2 seconds.
- **Pure Go Standard Library (`0` External Packages):** Compiles into a single lightweight local web server bound strictly to `127.0.0.1:4892`.

---

## Quick Start (No Go Required)

### Option 1: Direct Download (Fastest)
1. Download **`TempMailOTP.exe`** from the [**Releases**](https://github.com/hyxfv/TempMailOTP/releases) page.
2. Double-click **`TempMailOTP.exe`** — your browser opens `http://127.0.0.1:4892` immediately.

### Option 2: One-Click Launcher (`run.bat`)
1. Clone or download this repository.
2. Double-click **`run.bat`** — it downloads the latest prebuilt `TempMailOTP.exe` (or compiles locally if Go is already installed) and launches the web UI.

---

## Project Structure

```text
TempMailOTP/
├── .github/workflows/release.yml   # Auto-builds TempMailOTP.exe on git tag push
├── main.go                         # HTTP server, provider fallback, OTP parser & UI
├── main_test.go                    # Unit tests for OTP extraction & API endpoints
├── run.bat                         # One-click Windows launcher (no Go required)
├── setup.ps1                       # Fast release fetcher / local Go build fallback
├── go.mod                          # Go 1.22 module file
├── LICENSE                         # MIT License
└── README.md                       # Documentation
```

---

## Automated GitHub Releases

This repo includes a GitHub Actions workflow (`.github/workflows/release.yml`) that runs `go test` and compiles `TempMailOTP.exe` automatically whenever you push a version tag:

```bash
git tag v1.0.0
git push origin v1.0.0
```
