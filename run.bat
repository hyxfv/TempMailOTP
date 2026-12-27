@echo off
title TempMail OTP
color 0B
setlocal

set "DIR=%~dp0"
set "EXE=%DIR%TempMailOTP.exe"

:: 1. If binary already exists, launch immediately
if exist "%EXE%" (
    start "" "%EXE%"
    exit /b 0
)

:: 2. Download prebuilt binary from GitHub Releases (no Go compiler needed!)
echo [Setup] Fetching prebuilt TempMailOTP.exe...
powershell -NoProfile -ExecutionPolicy Bypass -File "%DIR%setup.ps1"

if exist "%EXE%" (
    start "" "%EXE%"
    exit /b 0
)

color 0C
echo [Error] Could not download or build TempMailOTP.exe.
pause
exit /b 1
