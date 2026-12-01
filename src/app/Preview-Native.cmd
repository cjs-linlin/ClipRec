@echo off
setlocal
cd /d "%~dp0"
start "" powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -WindowStyle Hidden -File "%~dp0NativeEditor.ps1" -VideoPath "%~dp0assets\demo.mp4" -OutputDir "D:\downloads\ClipRec" -ClipRecExe "%~dp0ClipRec.exe"
