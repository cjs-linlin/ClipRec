# Portable FFmpeg prerequisite, no administrator rights required.
# Downloads from https://www.gyan.dev/ffmpeg/builds/ (third-party FFmpeg distributor).
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$target = Join-Path $root 'tools'
if ((Test-Path (Join-Path $target 'ffmpeg.exe')) -and (Test-Path (Join-Path $target 'ffprobe.exe'))) {
    Write-Host 'FFmpeg already installed.'
    exit 0
}
$work = Join-Path $env:TEMP ('ClipRec-FFmpeg-' + [guid]::NewGuid().ToString('N'))
$zip = Join-Path $work 'ffmpeg.zip'
$unpack = Join-Path $work 'unpacked'
try {
    New-Item -ItemType Directory -Path $work -Force | Out-Null
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $url = 'https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip'
    Write-Host 'Downloading FFmpeg from:' $url
    Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
    Write-Host 'Extracting FFmpeg...'
    Expand-Archive -LiteralPath $zip -DestinationPath $unpack -Force
    $binary = Get-ChildItem -LiteralPath $unpack -Recurse -Filter ffmpeg.exe -File | Select-Object -First 1
    $probe = Get-ChildItem -LiteralPath $unpack -Recurse -Filter ffprobe.exe -File | Select-Object -First 1
    if (-not $binary -or -not $probe) { throw 'FFmpeg archive does not contain the expected files.' }
    New-Item -ItemType Directory -Path $target -Force | Out-Null
    Copy-Item -LiteralPath $binary.FullName -Destination (Join-Path $target 'ffmpeg.exe') -Force
    Copy-Item -LiteralPath $probe.FullName -Destination (Join-Path $target 'ffprobe.exe') -Force
    Write-Host 'Setup complete. FFmpeg was installed locally.' -ForegroundColor Green
    exit 0
}
catch {
    Write-Error "FFmpeg setup failed: $_"
    exit 1
}
finally {
    if (Test-Path $work) { Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue }
}
