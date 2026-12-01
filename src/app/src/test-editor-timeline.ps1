param([Parameter(Mandatory=$true)][string]$TestRoot)
$AppRoot=Split-Path $PSScriptRoot
$ErrorActionPreference='Stop'
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$p=Join-Path $AppRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null;$ast=[Management.Automation.Language.Parser]::ParseFile($p,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$s=[IO.File]::ReadAllText($p);$trap=$ast.Find({param($n) $n -is [Management.Automation.Language.TrapStatementAst]},$true)
$s=$s.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$AppRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot)
$env:CLIPREC_G2_TEST_PROFILE=''
$video=Join-Path $AppRoot 'assets\demo.mp4';if(-not(Test-Path -LiteralPath $video)){$video=Join-Path $AppRoot 'assets\g2-demo.mp4'}
. ([scriptblock]::Create($s)) -VideoPath $video -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $AppRoot 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:assertions=0
function Assert($condition,[string]$name){if(-not $condition){throw $name};$script:assertions++}
function Near([double]$a,[double]$b,[string]$name){Assert ([Math]::Abs($a-$b) -lt 0.00001) ($name+': '+$a+' != '+$b)}
$script:duration=20
$script:clips.Add((New-ClipFromParts @(@{Start=0.0;End=4.0},@{Start=8.0;End=10.0})))
$script:clips.Add((New-ClipFromParts @(@{Start=12.0;End=16.0})))
$script:wave=@(for($i=0;$i -lt 2048;$i++){[Math]::Abs([Math]::Sin($i/13.0))})
$r=$script:window.Content;$r.Measure([Windows.Size]::new(1360,860));$r.Arrange([Windows.Rect]::new(0,0,1360,860));$r.UpdateLayout();Render-Timeline;$r.UpdateLayout()
Assert ($script:playheadTransform -is [Windows.Media.TranslateTransform]) 'Render transform missing'
Near ([Windows.Controls.Canvas]::GetLeft($script:playhead)) 56 'playhead origin'
Assert (-not $script:playhead.UseLayoutRounding -and -not $script:PlayheadLayer.SnapsToDevicePixels) 'Fractional translation must be retained'
$visuals=@($script:Timeline.Children);$head=$script:playhead
$expected=@(@(2,2),@(9,5),@(14,8),@(6,4),@(20,10),@(-1,0))
foreach($pair in $expected){Refresh-Position $pair[0];Near $script:Seek.Value $pair[1] 'source/edit mapping';Near $script:playheadTransform.X (Get-EditorTimelineX $pair[1]) 'playhead/edit mapping'}
$previous=-1.0
for($frame=0;$frame -le 120;$frame++){
 Refresh-Position ($frame/60.0)
 Assert ($script:playheadTransform.X -gt $previous) ("Smooth movement failed: frame={0}; x={1}; previous={2}" -f $frame,$script:playheadTransform.X,$previous)
 $previous=$script:playheadTransform.X
 Assert ([object]::ReferenceEquals($script:playhead,$head)) 'Per-frame update replaced playhead'
 Assert ([object]::ReferenceEquals($script:Timeline.Children[0],$visuals[0])) 'Per-frame update rebuilt clip visuals'
 Near ([Windows.Controls.Canvas]::GetLeft($script:playhead)) 56 'Per-frame update changed layout position'
}
$peak=($script:wave|Measure-Object -Maximum).Maximum
$borders=@($script:Timeline.Children|Where-Object{$_ -is [Windows.Controls.Border]})
for($clipIndex=0;$clipIndex -lt $borders.Count;$clipIndex++){
 $b=$borders[$clipIndex];$paths=@($b.Child.Children|Where-Object{$_ -is [Windows.Shapes.Path]})
 Assert ($paths.Count -eq 1) 'Waveform must use one path per clip'
 Assert $paths[0].Data.IsFrozen 'Waveform geometry is mutable'
 Assert (-not $paths[0].IsHitTestVisible) 'Waveform intercepts clip clicks'
 $figures=[Windows.Media.PathGeometry]::CreateFromGeometry($paths[0].Data).Figures
 $count=[Math]::Max(1,[int](($b.Width-16)/3.5));Assert ($figures.Count -eq $count) 'Wave bar count changed'
 $item=$script:timelineLayout[$clipIndex]
 for($j=0;$j -lt $count;$j++){
  $source=Edit-To-Source ($item.start+$item.duration*($j+0.5)/$count)
  $index=[Math]::Min($script:wave.Count-1,[Math]::Max(0,[int][Math]::Floor($source/$script:duration*$script:wave.Count)))
  $height=[Math]::Max(2,22*[double]$script:wave[$index]/$peak)
  Near $figures[$j].StartPoint.X (8+$j*3.5) 'wave x unchanged'
  Near $figures[$j].StartPoint.Y (87-$height) 'composite waveform source mapping unchanged'
 }
}
# The registration state can be exercised with a visibility model; never Show a real window.
$realWindow=$script:window
$script:window=[pscustomobject]@{IsVisible=$true;WindowState='Normal'}
$script:mediaReady=$true;$script:playing=$true;Update-PositionRendering
Assert $script:positionRenderingActive 'Playing must subscribe rendering'
Update-PositionRendering;Assert $script:positionRenderingActive 'Repeated activation lost subscription'
$script:Media.Position=[TimeSpan]::FromSeconds(1.25);$script:positionRenderingHandler.Invoke($null,[EventArgs]::Empty)
Near $script:Seek.Value 1.25 'Rendering callback reads media clock'
$script:playing=$false;Update-PositionRendering;Assert (-not $script:positionRenderingActive) 'Pause must unsubscribe rendering'
$script:playing=$true;$script:window.WindowState='Minimized';Update-PositionRendering;Assert (-not $script:positionRenderingActive) 'Minimized renderer active'
$script:window.WindowState='Normal';$script:fullScreen=$true;Update-PositionRendering;Assert (-not $script:positionRenderingActive) 'Hidden full-screen timeline renderer active'
$script:fullScreen=$false;$script:mediaReady=$false;Update-PositionRendering;Assert (-not $script:positionRenderingActive) 'Failed media renderer active'
$script:mediaReady=$true;Update-PositionRendering;Assert $script:positionRenderingActive 'Resume must subscribe rendering'
$script:window=$realWindow
Assert ([Windows.Interop.WindowInteropHelper]::new($realWindow).Handle -eq [IntPtr]::Zero) 'Native desktop window created'
Assert ($null -eq $script:exportProcess -and $null -eq $script:waveProcess -and $null -eq $script:thumbnailProcess) 'Media process started'
$realWindow.Close()
Assert (-not $script:positionRenderingActive) 'Close must remove static rendering handler'
Write-Output ('PASS: '+$script:assertions+' assertions; 120 simulated 60-Hz movement intervals, composite-wave sampling, no clip rebuild per frame, rendering lifecycle, no native window/media process.')
