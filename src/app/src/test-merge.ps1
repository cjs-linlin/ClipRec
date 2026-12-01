$ErrorActionPreference='Stop'
$path=Join-Path (Split-Path $PSScriptRoot) 'NativeEditor.ps1'
$tokens=$null;$errors=$null;$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
foreach($name in @('Snapshot','Restore','Push-History','Do-Undo','Merge-Adjacent')){
 $f=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name},$true)
 if(-not $f){throw "Missing $name"};Invoke-Expression $f.Extent.Text
}
. (Join-Path (Split-Path $PSScriptRoot) 'JsonArray.ps1')
. (Join-Path (Split-Path $PSScriptRoot) 'ClipModel.ps1')
function Sync-UI {}
function Seek-Source([double]$x) {}
function Set-Status([string]$message,[bool]$isError=$false) {$script:lastStatus=$message}
$script:clips=New-Object 'System.Collections.Generic.List[object]';$script:undo=New-Object Collections.Stack;$script:redo=New-Object Collections.Stack
$script:multiSelected=New-Object 'System.Collections.Generic.HashSet[int]';[void]$script:multiSelected.Add(0)
$script:clips.Add([pscustomobject]@{Start=0.0;End=3.5});$script:clips.Add([pscustomobject]@{Start=3.5;End=7.0});$script:selected=0
Merge-Adjacent
if($script:clips.Count -ne 1 -or $script:clips[0].End -ne 7){throw 'Continuous merge failed'}
Do-Undo
if($script:clips.Count -ne 2 -or $script:clips[0].End -ne 3.5){throw 'Merge undo failed'}
$script:clips[1]=New-ClipFromParts @([pscustomobject]@{Start=4.0;End=7.0});$script:selected=0;Merge-Adjacent
if($script:clips.Count -ne 1 -or @(Get-ClipParts $script:clips[0]).Count -ne 2 -or (Get-ClipDuration $script:clips[0]) -ne 6.5){throw 'Merge restored deleted gap'}
Do-Undo
$script:clips[1]=New-ClipFromParts @([pscustomobject]@{Start=3.5;End=7.0});$script:clips.Add([pscustomobject]@{Start=7.0;End=9.0});$script:multiSelected.Clear();[void]$script:multiSelected.Add(0);[void]$script:multiSelected.Add(1);[void]$script:multiSelected.Add(2)
Merge-Adjacent
if($script:clips.Count -ne 1 -or $script:clips[0].End -ne 9){throw 'Multi-selection merge failed'}
'Merge and undo regression passed'
