$ErrorActionPreference='Stop'
. (Join-Path (Split-Path $PSScriptRoot) 'JsonArray.ps1')
$empty=@(Read-JsonArray '[]')
if($empty.Count -ne 0){throw 'Empty waveform must have zero elements'}
$wave=@(Read-JsonArray '[0.1,0.2]')
if($wave.Count -ne 2 -or [double]$wave[0] -ne 0.1){throw 'Wave samples must be flat numbers'}
$history=@(Read-JsonArray '[{"start":0,"end":1},{"start":2,"end":3}]')
if($history.Count -ne 2 -or $history[1].start -ne 2){throw 'History must be a flat clip list'}
Write-Output 'JSON array regression passed'
