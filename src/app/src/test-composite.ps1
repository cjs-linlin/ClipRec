$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot
. (Join-Path $root 'ClipModel.ps1')
$tokens=$null;$errors=$null;$ast=[Management.Automation.Language.Parser]::ParseFile((Join-Path $root 'NativeEditor.ps1'),[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
foreach($name in @('Total-Duration','Edit-To-Source','Source-To-Edit')){$f=$ast.Find({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq $name},$true);Invoke-Expression $f.Extent.Text}
$script:clips=New-Object 'System.Collections.Generic.List[object]'
$c=New-ClipFromParts @([pscustomobject]@{Start=0.0;End=3.0},[pscustomobject]@{Start=7.0;End=10.0})
$script:clips.Add($c)
if((Total-Duration) -ne 6 -or (Edit-To-Source 3) -ne 7 -or (Edit-To-Source 4) -ne 8 -or (Source-To-Edit 8) -ne 4){throw 'Composite timeline mapping failed'}
$cut=Slice-Clip $c 2.0 4.0;$parts=@(Get-ClipParts $cut)
if($parts.Count -ne 2 -or $parts[0].Start -ne 2 -or $parts[0].End -ne 3 -or $parts[1].Start -ne 7 -or $parts[1].End -ne 8){throw 'Composite trim restored deleted content'}
'Composite timeline and trim passed'
