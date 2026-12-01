$ErrorActionPreference='Stop'
Add-Type -AssemblyName PresentationCore
. (Join-Path (Split-Path $PSScriptRoot) 'ClipModel.ps1')
$scriptPath=Join-Path (Split-Path $PSScriptRoot) 'NativeEditor.ps1'
$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($scriptPath,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
foreach($name in @('Total-Duration','Edit-To-Source','Select-Clip')) {
  $f=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name},$true)
  if(-not $f){throw "Missing $name"}; Invoke-Expression $f.Extent.Text
}
$call=$ast.Find({param($node) $node -is [Management.Automation.Language.InvokeMemberExpressionAst] -and $node.Member.Value -eq 'Add_PreviewMouseLeftButtonDown'},$true)
if(-not $call){throw 'Timeline handler missing'}
$handler=[scriptblock]::Create($call.Arguments[0].Extent.Text.TrimStart('{').TrimEnd('}'))
$script:clips=New-Object 'System.Collections.Generic.List[object]'
$script:clips.Add([pscustomobject]@{Start=0.0;End=5.0});$script:clips.Add([pscustomobject]@{Start=10.0;End=15.0})
$script:multiSelected=New-Object 'System.Collections.Generic.HashSet[int]';[void]$script:multiSelected.Add(0)
$script:Timeline=[pscustomobject]@{ActualWidth=100.0}
function Sync-UI {}
function Seek-Source([double]$value) {$script:target=$value}
function Set-Status([string]$text) {}
function Format-Time([double]$value) { return "$value" }
foreach($case in @(@(25,2.5,0),@(75,12.5,1))) {
 $e=[pscustomobject]@{OriginalSource=$script:Timeline;Handled=$false;X=[double]$case[0]}
 $e|Add-Member ScriptMethod GetPosition {param($element) [pscustomobject]@{X=$this.X}}
 & $handler $script:Timeline $e
 if([Math]::Abs($script:target-$case[1]) -gt 0.001 -or $script:selected -ne $case[2] -or -not $e.Handled){throw "Click mapping failed at $($case[0]): target=$script:target selected=$script:selected handled=$($e.Handled)"}
}
Select-Clip 0 $false;Select-Clip 1 $true
if($script:multiSelected.Count -ne 2 -or -not $script:multiSelected.Contains(0) -or -not $script:multiSelected.Contains(1)){throw 'Ctrl multi-select failed'}
Select-Clip 0 $true
if($script:multiSelected.Count -ne 1 -or -not $script:multiSelected.Contains(1)){throw 'Ctrl deselection failed'}
'Timeline click mapping passed'
