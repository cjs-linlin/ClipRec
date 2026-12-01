param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
. (Join-Path (Split-Path $PSScriptRoot) 'EditorSettings.ps1')
[void][IO.Directory]::CreateDirectory($TestRoot)
$default=Join-Path $TestRoot 'default';$chosen=Join-Path $TestRoot 'chosen'
[void][IO.Directory]::CreateDirectory($default);[void][IO.Directory]::CreateDirectory($chosen)
$path=Join-Path $TestRoot 'editor-settings.json'
$tests=0
function Assert($value,[string]$message){if(-not $value){throw $message};$script:tests++}
$missing=Read-EditorSettings $path $default
Assert ($missing.settings.height -eq 0 -and $missing.settings.outputDir -eq $default) 'missing defaults'
$applied=New-EditorSettings $default
$draft=Copy-EditorSettings $applied;$draft.outputDir=$chosen;$draft.height=720;$draft.fps=24;$draft.openAfterSave=$false;$draft.range='selected'
Assert ($applied.outputDir -eq $default -and $applied.height -eq 0) 'draft modified applied state'
$saved=Submit-EditorSettings $path $draft
$again=Read-EditorSettings $path $default
Assert ($again.settings.outputDir -eq $chosen -and $again.settings.height -eq 720 -and $again.settings.fps -eq 24 -and -not $again.settings.openAfterSave) 'cross launch settings'
$keys=@(($([IO.File]::ReadAllText($path)|ConvertFrom-Json)).PSObject.Properties.Name)|Sort-Object
Assert (($keys -join ',') -eq 'fps,height,openAfterSave,outputDir') 'extra persisted fields'
$saved.fps=30;[void](Submit-EditorSettings $path $saved)
Assert ((Read-EditorSettings $path $default).settings.fps -eq 30) 'atomic existing replacement'
$before=[IO.File]::ReadAllText($path)
$invalid=Copy-EditorSettings $saved;$invalid.height=721
$failed=$false;try{[void](Submit-EditorSettings $path $invalid)}catch{$failed=$true}
Assert ($failed -and [IO.File]::ReadAllText($path) -eq $before) 'invalid values changed file'
$failed=$false;try{[void](Submit-EditorSettings $TestRoot $saved)}catch{$failed=$true}
Assert ($failed -and $applied.outputDir -eq $default) 'save failure changed active settings'
[IO.Directory]::Delete($chosen)
$fallback=Read-EditorSettings $path $default
Assert ($fallback.settings.outputDir -eq $default -and $fallback.warning) 'deleted directory startup fallback'
$exportFallback=Resolve-EditorDirectory $chosen $default
Assert ($exportFallback.path -eq $default -and $exportFallback.warning) 'deleted directory export fallback'
$blocked=Join-Path $TestRoot 'blocked';[IO.File]::WriteAllText($blocked,'file')
$unavailable=Resolve-EditorDirectory $chosen $blocked
Assert (-not $unavailable.path -and $unavailable.warning) 'unavailable fallback must be nonfatal'
[IO.File]::WriteAllText($path,'{broken')
$corrupt=Read-EditorSettings $path $default
Assert ($corrupt.settings.fps -eq 0 -and $corrupt.warning) 'corrupt config'
$bad=New-EditorSettings $default;$bad.openAfterSave='false'
$failed=$false;try{Test-EditorSettings $bad}catch{$failed=$true}
Assert $failed 'string boolean accepted'
foreach($relative in @('C:relative','\exports')){
 $bad=New-EditorSettings $default;$bad.outputDir=$relative
 $failed=$false;try{Test-EditorSettings $bad}catch{$failed=$true}
 Assert $failed ('drive relative path accepted: '+$relative)
}
Write-Output ('Editor settings: '+$tests+' assertions passed')
