param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$path=Join-Path $root 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$source=[IO.File]::ReadAllText($path);$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$root.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot);$env:CLIPREC_G2_TEST_PROFILE='';$env:CLIPREC_EDITOR_TRACE_PATH=''
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $root 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $root 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($condition,[string]$name){if(-not $condition){throw $name};$script:checks++}
function Near([double]$a,[double]$b,[string]$name){Assert ([Math]::Abs($a-$b) -lt 0.00001) ($name+': '+$a+' != '+$b)}
# Simulate an already-prerolled decoder for these seek/presentation tests.
$script:mediaReady=$true
$script:duration=20.0;$script:clips.Add([pscustomobject]@{Start=0.0;End=20.0})
$visual=$script:window.Content;$visual.Measure([Windows.Size]::new(1360,860));$visual.Arrange([Windows.Rect]::new(0,0,1360,860));$visual.UpdateLayout();Render-Timeline;$visual.UpdateLayout()
$presenter=$script:positionPresenter;$beforeSeeks=$presenter.UserSeekRequests;$beforeText=$presenter.TextUpdates
for($frame=0;$frame -lt 120;$frame++){Refresh-Position ($frame/60.0)}
Assert ($presenter.UserSeekRequests -eq $beforeSeeks) 'Playback frames entered user seek callback'
Assert ($presenter.TextUpdates-$beforeText -le 2) 'Time text refreshed every frame'
$track=$script:Seek.Template.FindName('PART_Track',$script:Seek)
foreach($seconds in @(0.0,0.016666,3.25,19.999,20.0)){
 Refresh-Position $seconds;$visual.UpdateLayout()
 $point=$track.Thumb.TransformToAncestor($script:SeekHost).Transform([Windows.Point]::new(4.5,4.5))
 Near $point.X ($script:SeekThumb.RenderTransform.X+4.5) 'Visual/input thumb mismatch'
 Near $script:SeekThumb.RenderTransform.X ($seconds/20.0*($script:SeekHost.ActualWidth-9.0)) 'Fractional upper progress mismatch'
}
$border=@($script:Timeline.Children|Where-Object{$_ -is [Windows.Controls.Border]})[0]
Assert (@($border.Child.Children|Where-Object{$_ -is [Windows.Controls.TextBlock] -or $_ -is [Windows.Controls.Image]}).Count -eq 0) 'Track still contains cover or text'
Near $border.Height 92 'Clip height changed';Near $border.CornerRadius.TopLeft 5 'Clip radius changed'
Assert (-not $source.Contains('ClipRec-thumb-') -and -not $source.Contains('thumbnailProcess')) 'Thumbnail job remains'
$script:Seek.Value=3.25
Near $script:Media.Position.TotalSeconds 3.25 'User seek did not reach media'
Assert ($presenter.UserSeekRequests -eq $beforeSeeks+1) 'User seek notification count'
Assert $presenter.HasPendingSeek 'Seek must wait for media synchronization'
$presenter.UpdateSource(1.0);Near $presenter.DisplaySeconds 3.25 'Old media position bounced after seek'
$presenter.UpdateSource(3.25);Assert (-not $presenter.HasPendingSeek) 'Synchronized seek remains pending'
$drag=[Windows.Controls.Primitives.DragStartedEventArgs]::new(0,0);$drag.RoutedEvent=[Windows.Controls.Primitives.Thumb]::DragStartedEvent;$script:Seek.RaiseEvent($drag)
Assert $presenter.IsUserInteracting 'Drag ownership not acquired'
$script:Seek.Value=7.25;$presenter.UpdateSource(2.0);Near $script:Seek.Value 7.25 'Playback overwrote dragged value';Near $presenter.DisplaySeconds 7.25 'Drag visual did not follow input'
$presenter.CancelPendingSeek();$target=0.0;Assert ($presenter.GetPlaybackBoundary(20,[ref]$target) -eq 0) 'Old end clock paused playback during drag'
$end=[Windows.Controls.Primitives.DragCompletedEventArgs]::new(0,0,$false);$end.RoutedEvent=[Windows.Controls.Primitives.Thumb]::DragCompletedEvent;$script:Seek.RaiseEvent($end)
Assert (-not $presenter.IsUserInteracting) 'Drag ownership not released'
$presenter.UpdateSource(7.25)
$presenter.NotifySeek(9);$presenter.CancelPendingSeek();$presenter.UpdateSource(2);Near $presenter.DisplaySeconds 2 'Cancelled seek retained old target'
$presenter.NotifySeek(8);$presenter.UpdateSource(1);Near $presenter.DisplaySeconds 8 'Pending seek target lost'
Start-Sleep -Milliseconds 550;$presenter.UpdateSource(1);Near $presenter.DisplaySeconds 1 'Expired seek did not restore media clock';Assert (-not $presenter.HasPendingSeek) 'Expired seek remains pending'
$script:clips.Clear();$script:clips.Add((New-ClipFromParts @(@{Start=0.0;End=4.0},@{Start=8.0;End=10.0})));$script:clips.Add([pscustomobject]@{Start=12.0;End=16.0});Render-Timeline
foreach($sample in @(0.0,1.125,4,6,8,9.75,10,11,12,15.125,20)){
 Near ($presenter.SourceToEdit($sample)) (Source-To-Edit $sample) 'Composite/gap mapping differs'
 $edited=Source-To-Edit $sample;Near ($presenter.EditToX($edited)) (Get-EditorTimelineX $edited) 'Clip gap geometry differs'
}
$target=0.0;Assert ($presenter.GetPlaybackBoundary(2,[ref]$target) -eq 0) 'Inside source part should continue'
Assert ($presenter.GetPlaybackBoundary(4,[ref]$target) -eq 1) 'Deleted range did not jump';Near $target 8 'Deleted range jump target'
Assert ($presenter.GetPlaybackBoundary(16,[ref]$target) -eq 2) 'Final clip did not pause'
$presenter.NotifySeek(2);Assert ($presenter.GetPlaybackBoundary(15.99,[ref]$target) -eq 0) 'Old end clock paused pending seek'
$presenter.NotifySeek(9);Assert ($presenter.GetPlaybackBoundary(4.2,[ref]$target) -eq 0) 'Old gap clock replaced pending seek'
$presenter.CancelPendingSeek()
$old=$script:window;$script:window=[pscustomobject]@{IsVisible=$true;WindowState='Normal'};$script:playing=$true;$script:mediaReady=$true
Update-PositionRendering;Assert $presenter.IsRunning 'Visible playback renderer not attached'
$script:buffering=$true;Update-PositionRendering;Assert (-not $presenter.IsRunning) 'Buffering renderer not stopped'
$script:buffering=$false;Update-PositionRendering;Assert $presenter.IsRunning 'Buffering end did not resume rendering'
$script:window=$old
Assert ([Windows.Interop.WindowInteropHelper]::new($old).Handle -eq [IntPtr]::Zero) 'Native window was created'
$old.Close();Assert (-not $presenter.IsRunning) 'Close left static renderer attached'
$oldSeeks=$presenter.UserSeekRequests;$script:Seek.Value=1;Assert ($presenter.UserSeekRequests -eq $oldSeeks) 'Dispose left input callback attached'
Write-Output ('PASS: '+$script:checks+' presentation assertions; no script seeks from frame writes, second-only text, subpixel/input alignment, drag ownership, pending seek, parts/boundaries, buffer/close lifecycle; no native window.')
