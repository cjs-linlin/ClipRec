$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
if (-not (Test-Path -LiteralPath $csc)) { throw '找不到 .NET Framework C# 编译器，请安装或启用 .NET Framework 4.x。' }
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw '找不到 Go，请安装 Go 1.23 或更新版本并重新打开终端。' }
New-Item -ItemType Directory -Force -Path build | Out-Null
& $csc /nologo /target:library /optimize+ /out:ClipRec.Interop.dll src\ClipRecInterop.cs
if ($LASTEXITCODE -ne 0) { throw 'C# 编译失败。' }
Push-Location src
try {
    & go build '-ldflags=-H windowsgui' -o ..\ClipRec.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go 编译失败。' }
} finally { Pop-Location }
& (Join-Path $PSScriptRoot 'Update-AppIcon.ps1') -ExePath (Join-Path $PSScriptRoot 'ClipRec.exe')
Copy-Item -LiteralPath ClipRec.exe -Destination build\ClipRec.exe -Force
Write-Host '构建完成：ClipRec.exe。运行前请确保已安装 FFmpeg。'
