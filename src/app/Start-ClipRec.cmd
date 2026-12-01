@echo off
setlocal
cd /d "%~dp0"
if not exist "ClipRec.exe" (
  echo ClipRec.exe was not found. Build the project first; see README.txt.
  pause
  exit /b 1
)
if exist "ffmpeg.exe" if exist "ffprobe.exe" goto start
if exist "tools\ffmpeg.exe" if exist "tools\ffprobe.exe" goto start
where ffmpeg.exe >nul 2>&1
if errorlevel 1 goto install
where ffprobe.exe >nul 2>&1
if not errorlevel 1 goto start
:install
echo ClipRec needs FFmpeg for recording and export.
echo First run: download tools from gyan.dev, or copy ffmpeg.exe and ffprobe.exe into this folder.
echo Press Ctrl+C to cancel setup.
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0Install-FFmpeg.ps1"
if errorlevel 1 (
  echo FFmpeg setup failed. Read README.txt for manual installation.
  pause
  exit /b 1
)
:start
start "" "%~dp0ClipRec.exe"
