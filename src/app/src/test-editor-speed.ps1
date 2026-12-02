param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$source=[IO.File]::ReadAllText($path)
$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot);$env:CLIPREC_G2_TEST_PROFILE='';$env:CLIPREC_EDITOR_TRACE_PATH=''
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $appRoot 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($condition,[string]$name){if(-not $condition){throw $name};$script:checks++}
function Near([double]$actual,[double]$expected,[string]$name){Assert ([Math]::Abs($actual-$expected) -lt 0.00001) ($name+': '+$actual+' != '+$expected)}
function Get-VisualDescendants($node){
 $node
 for($i=0;$i -lt [Windows.Media.VisualTreeHelper]::GetChildrenCount($node);$i++){Get-VisualDescendants ([Windows.Media.VisualTreeHelper]::GetChild($node,$i))}
}
function Resize-Editor([double]$width){
 $script:visual.Measure([Windows.Size]::new($width,860));$script:visual.Arrange([Windows.Rect]::new(0,0,$width,860));$script:visual.UpdateLayout()
}
function Save-Offscreen([string]$name){
 $bitmap=[Windows.Media.Imaging.RenderTargetBitmap]::new(1360,860,96,96,[Windows.Media.PixelFormats]::Pbgra32);$bitmap.Render($script:visual)
 $encoder=[Windows.Media.Imaging.PngBitmapEncoder]::new();$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($bitmap))
 $stream=[IO.File]::Create((Join-Path $TestRoot $name));try{$encoder.Save($stream)}finally{$stream.Dispose()}
}
function Check-OutputClocks([double]$edited,[double]$total,[double]$rate){
 Near $script:positionPresenter.DisplaySeconds ($edited/$rate) 'Output display time'
 Assert ($script:Clock.Text -eq (Format-Time ($edited/$rate))) 'Current clock did not use output time'
 Assert ($script:playheadLabel.Text -eq $script:Clock.Text) 'Playhead/current clocks differ'
 Assert ($script:ClockTotal.Text -eq ('/ '+(Format-Time ($total/$rate)))) 'Total clock did not use output time'
 Near $script:Seek.Value $edited 'Seek input stopped using raw edited time'
 Near $script:Seek.Maximum $total 'Seek range stopped using raw edited time'
 Near $script:SeekThumb.RenderTransform.X ($edited/$total*($script:SeekHost.ActualWidth-9)) 'Progress fraction changed with speed'
 Near $script:playheadTransform.X (Get-EditorTimelineX $edited) 'Playhead geometry changed with speed'
 $labels=@($script:TimelineRuler.Children|Where-Object{$_ -is [Windows.Controls.TextBlock]})
 Assert ($labels.Count -gt 1) 'Ruler labels missing'
 foreach($label in $labels){
  $parts=$label.Text.Split(':');$output=[int]$parts[0]*60+[int]$parts[1]
  Assert ($output -le $total/$rate) 'Ruler extends beyond output duration'
  Near ([Windows.Controls.Canvas]::GetLeft($label)) ([Math]::Min($script:TimelineRuler.ActualWidth-49,56+(Get-EditorTimelineX ($output*$rate)))) 'Ruler output/source mapping'
 }
}
$script:duration=60
$script:clips.Add((New-ClipFromParts @(@{Start=0.0;End=20.0},@{Start=25.0;End=40.0})))
$script:clips.Add((New-ClipFromParts @(@{Start=42.0;End=54.4})))
$script:wave=@(for($i=0;$i -lt 2048;$i++){[Math]::Abs([Math]::Sin($i/13.0))})
$script:visual=$script:window.Content;Resize-Editor 1360
$script:Media.Position=[TimeSpan]::FromSeconds(34);Sync-UI;$script:visual.UpdateLayout()
$presenter=$script:positionPresenter;$initial=Snapshot;$beforeSeeks=$presenter.UserSeekRequests
Near (Total-Duration) 47.4 'Composite duration'
Near ($presenter.SourceToEdit(34)) 29 'Composite source/edit mapping'
foreach($setting in @(@(5,2.0,'2x'),@(0,0.5,'half'),@(3,1.25,''),@(2,1.0,'1x'))){
 $script:Speed.SelectedIndex=[int]$setting[0];$rate=[double]$setting[1];$script:visual.UpdateLayout()
 Near $script:Media.SpeedRatio $rate 'Media playback speed'
 Near $script:Media.Position.TotalSeconds 34 'Speed switch moved media position'
 Assert ($presenter.UserSeekRequests -eq $beforeSeeks) 'Speed switch raised a seek request'
 Assert ((Snapshot) -eq $initial) 'Speed switch changed clips'
 Assert ($script:undo.Count -eq 0 -and $script:redo.Count -eq 0) 'Speed switch changed history'
 Assert ($script:selected -eq 0 -and $script:multiSelected.Count -eq 1 -and $script:multiSelected.Contains(0)) 'Speed switch changed selection'
 Assert ($script:TimeLabel.Text -eq ('2 段  ·  导出 '+(Format-Time (47.4/$rate)))) 'Export/current duration differs'
 Check-OutputClocks 29 47.4 $rate
 foreach($width in @(760,1800,1360)){
  Resize-Editor $width
  Check-OutputClocks 29 47.4 $rate
  Assert ($presenter.UserSeekRequests -eq $beforeSeeks) 'Resize raised a seek request'
  Near $script:Media.Position.TotalSeconds 34 'Resize moved media position'
  Assert ($script:Timeline.ActualWidth -ge $width-120) 'Timeline did not fill the viewport'
 }
 if($setting[2]){Save-Offscreen ('speed-'+$setting[2]+'-offscreen.png')}
}
$script:Speed.SelectedIndex=5
$script:Seek.Value=31
Near $script:Media.Position.TotalSeconds 36 '2x seek changed source mapping'
Near $presenter.DisplaySeconds 15.5 '2x seek display time'
Assert ($presenter.UserSeekRequests -eq $beforeSeeks+1) '2x seek notification count'
$presenter.UpdateSource(34);Near $presenter.DisplaySeconds 15.5 'Pending seek bounced to old source at 2x'
$presenter.UpdateSource(36);Assert (-not $presenter.HasPendingSeek) '2x source did not synchronize'
$drag=[Windows.Controls.Primitives.DragStartedEventArgs]::new(0,0);$drag.RoutedEvent=[Windows.Controls.Primitives.Thumb]::DragStartedEvent;$script:Seek.RaiseEvent($drag)
$script:Seek.Value=36;$presenter.UpdateSource(0)
Near $script:Media.Position.TotalSeconds 43 '2x drag changed composite seek mapping'
Near $presenter.DisplaySeconds 18 '2x drag display time'
Assert $presenter.IsUserInteracting 'Preview slider lost drag ownership'
$end=[Windows.Controls.Primitives.DragCompletedEventArgs]::new(0,0,$false);$end.RoutedEvent=[Windows.Controls.Primitives.Thumb]::DragCompletedEvent;$script:Seek.RaiseEvent($end)
$presenter.CancelPendingSeek();$script:Media.Position=[TimeSpan]::FromSeconds(34);Refresh-Position
Split-At-Playhead
Assert ($script:clips.Count -eq 3) 'Split at 2x failed'
Near $script:clips[0].End 34 'Split used displayed time as source time'
Near (Total-Duration) 47.4 'Split changed duration'
$script:selected=1;$script:multiSelected.Clear();[void]$script:multiSelected.Add(1);Delete-Selected
Assert ($script:clips.Count -eq 2) 'Delete at 2x failed';Near (Total-Duration) 41.4 'Delete changed the wrong source duration'
Assert ($script:ClockTotal.Text -eq '/ 00:20') 'Delete did not refresh output duration'
Do-Undo;Assert ($script:clips.Count -eq 3) 'Undo at 2x failed';Near (Total-Duration) 47.4 'Undo did not restore duration'
$script:selected=0;$script:multiSelected.Clear();[void]$script:multiSelected.Add(0);[void]$script:multiSelected.Add(1);Merge-Adjacent
Assert ($script:clips.Count -eq 2) 'Merge at 2x failed';Near (Total-Duration) 47.4 'Merge changed duration'
foreach($sample in @(@(0,0),@(19.5,19.5),@(25,20),@(34.5,29.5),@(39.5,34.5),@(42.5,35.5),@(54.3,47.3))){Near (Source-To-Edit $sample[0]) $sample[1] 'Merge changed source coverage';Near (Edit-To-Source $sample[1]) $sample[0] 'Merge changed seek mapping'}
$nodes=@(Get-VisualDescendants $script:Timeline)
Assert (@($nodes|Where-Object{$_ -is [Windows.Controls.Primitives.Thumb]}).Count -eq 0) 'Clip trim thumbs remain in the rendered tree'
Assert (@($nodes|Where-Object{$_ -is [Windows.Shapes.Path] -and $_.Data -is [Windows.Media.StreamGeometry]}).Count -eq 2) 'Waveforms were removed with trim thumbs'
Assert ($null -eq $script:window.FindName('TimelineScrollbar')) 'Static timeline scrollbar remains'
Assert (-not $source.Contains('TimelineScrollbar')) 'Static timeline scrollbar remains wired'
Assert ($script:Seek.Template.FindName('PART_Track',$script:Seek).Thumb -is [Windows.Controls.Primitives.Thumb]) 'Preview slider thumb was removed'
Assert ([Windows.Interop.WindowInteropHelper]::new($script:window).Handle -eq [IntPtr]::Zero) 'Native window was created'
Assert ($null -eq $script:exportProcess -and $null -eq $script:waveProcess) 'Media process was started'
$script:window.Close()
Write-Output ('PASS: '+$script:checks+' speed/timeline assertions; 2x/0.5x/1.25x/1x clocks and rulers, composite seek/drag, resize, split/delete/undo/merge, no trim thumbs or static scrollbar; no native window/media process. Offscreen images are layout-only.')
