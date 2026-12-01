$ErrorActionPreference='Stop'
. (Join-Path (Split-Path $PSScriptRoot) 'ClipModel.ps1')
. (Join-Path (Split-Path $PSScriptRoot) 'EditorBehavior.ps1')
$tests=0
function Assert($value,[string]$message){if(-not $value){throw $message};$script:tests++}
$clips=@((New-ClipFromParts @(@{Start=0;End=2},@{Start=4;End=6})),@{Start=8;End=10},@{Start=12;End=14})
Assert ((Get-AdjacentClipTarget $clips 4.5 1).source -eq 8) 'merged source parts are one UI clip'
Assert ((Get-AdjacentClipTarget $clips 8.2 -1).source -eq 0) 'previous retained clip'
Assert ((Get-AdjacentClipTarget $clips 0 -1).source -eq 0) 'first boundary'
Assert ((Get-AdjacentClipTarget $clips 13 1).source -eq 12) 'last boundary'
Assert ((Get-AdjacentClipTarget $clips 8 1).source -eq 12) 'boundary belongs to next clip'
Assert ($null -eq (Get-AdjacentClipTarget @() 0 1)) 'empty timeline'
foreach($key in @('S','Delete','Space','Z','Y','M')){Assert ((Get-EditorKeyAction $key $true $true $false $false) -eq '') ('modal leaked '+$key)}
Assert ((Get-EditorKeyAction 'Escape' $false $true $true $true) -eq 'closeSettings') 'modal Escape precedence'
Assert ((Get-EditorKeyAction 'Escape' $false $false $true $true) -eq 'exitFullscreen') 'focused text swallowed Escape'
Assert ((Get-EditorKeyAction 'S' $false $false $false $true) -eq '') 'text field shortcut leaked'
foreach($success in @($false,$true)){foreach($copy in @($false,$true)){foreach($open in @($false,$true)){
  $expected=if(-not $success){'failed'}elseif($copy){'copy'}elseif($open){'openDirectory'}else{'saved'}
  Assert ((Get-ExportCompletionAction $success $copy $open) -eq $expected) 'completion callback combination'
}}}
foreach($state in @('Normal','Maximized')){
 $window=[pscustomobject]@{WindowState=$state;Left=20;Top=30;Width=1000;Height=700;RestoreBounds=[pscustomobject]@{Left=-1200;Top=80;Width=1100;Height=760};WindowStyle='SingleBorderWindow';ResizeMode='CanResize';Topmost=$false}
 $snapshot=Get-EditorWindowSnapshot $window
 $window.WindowState='Maximized';$window.Left=0;$window.Top=0;$window.Width=1920;$window.Height=1080;$window.WindowStyle='None';$window.ResizeMode='NoResize'
 Restore-EditorWindow $window $snapshot
 Assert ($window.WindowState -eq $state -and $window.Left -eq $snapshot.left -and $window.Top -eq $snapshot.top -and $window.Width -eq $snapshot.width -and $window.Height -eq $snapshot.height -and $window.WindowStyle -eq 'SingleBorderWindow') ('restore '+$state)
}
Write-Output ('Editor behavior: '+$tests+' assertions passed')
