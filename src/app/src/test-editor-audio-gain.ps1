param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
[void][IO.Directory]::CreateDirectory($TestRoot)
$env:TEMP=[IO.Path]::GetFullPath($TestRoot);$env:TMP=$env:TEMP
$video=Join-Path $TestRoot 'source.mp4';[IO.File]::WriteAllText($video,'owned source sentinel')
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$source=[IO.File]::ReadAllText($path);$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
. ([scriptblock]::Create($source)) -VideoPath $video -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $TestRoot 'NEVER-RUN.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0;$script:workerCount=0;$script:sourceCount=0;$script:cancelCount=0;$script:waitCount=0;$script:waveCount=0;$script:exportCount=0
function Assert($value,[string]$name){if(-not $value){throw $name};$script:checks++}
function Near([double]$actual,[double]$expected,[string]$name){Assert ([Math]::Abs($actual-$expected) -lt 0.00000001) ($name+': '+$actual+' != '+$expected)}
function New-FakeProcess {
 $stdin=[pscustomobject]@{};$stdin|Add-Member ScriptMethod Close {$script:cancelCount++}
 $p=[pscustomobject]@{HasExited=$false;ExitCode=0;StandardInput=$stdin;disposed=$false}
 $p|Add-Member ScriptMethod WaitForExit {param($timeout) $script:waitCount++;$this.HasExited=$true;return $true}
 $p|Add-Member ScriptMethod Dispose {$this.disposed=$true}
 return $p
}
function New-EditorAudioProcess($info){$script:workerCount++;$script:workerInfo=$info;if($script:launchFailure){throw 'fake preparation failure'};return (New-FakeProcess)}
function Set-EditorMediaSource([string]$path){$script:sourceCount++;$script:openedPath=$path}
function Start-EditorWaveform {$script:waveCount++;$script:waveSource=$VideoPath}
function New-EditorExportProcess($info){$script:exportCount++;$script:exportInfo=$info;return (New-FakeProcess)}
function New-ReadyResult([double]$base=8,[bool]$audio=$true) {
 $f=[IO.FileInfo]::new($VideoPath);$nanos=([long]$f.LastWriteTimeUtc.Ticks-[long]621355968000000000)*[long]100
 $p=$VideoPath;if($audio -and $base -gt 1){$p=Join-Path $script:audioPrepareDirectory 'proxy.mp4';[IO.File]::WriteAllText($p,'owned proxy sentinel')}
 return [pscustomobject]@{source=[IO.Path]::GetFullPath($VideoPath);sourceBytes=$f.Length;sourceModTimeNanos=$nanos;policyVersion=1;playbackPath=$p;duration=12.0;baseGain=$base;maxGain=([Math]::Floor($base*100)/100);hasAudio=$audio;warning=''}
}
function Reset-Scenario {
 $script:audioPrepareTimer.Stop();$script:audioWorkerStopped=Stop-EditorAudioPreparation;Remove-EditorAudioFiles
 $script:audioPreparationStarted=$false;$script:audioPreparationPending=$false;$script:audioPrepareProcess=$null
 $script:audioPrepareDirectory='';$script:audioPrepareSession='';$script:audioSourceAssigned=$false
 $script:mediaInitialized=$false;$script:mediaOpenFailed=$false;$script:editorClosing=$false;$script:mediaReady=$false
 $script:audioGain=1.0;$script:audioBaseGain=1.0;$script:audioMaxGain=1.0;$script:audioHasAudio=$true
 $script:Volume.Maximum=1;$script:Volume.Value=1;$script:duration=0;$script:playing=$false
 $script:launchFailure=$false;$script:audioWorkerStopped=$true;$script:timer.Stop();$script:waveTimer.Stop()
}
function Render-Evidence([int]$width,[int]$height,[string]$name) {
 $visual=$script:window.Content;$visual.Measure([Windows.Size]::new($width,$height));$visual.Arrange([Windows.Rect]::new(0,0,$width,$height));$visual.UpdateLayout()
 Assert ($script:Volume.ActualWidth -eq 74 -and $script:Volume.ActualHeight -eq 14) 'Original slider geometry changed'
 Assert ($script:VolumeLabel.ActualWidth -eq 42 -and $script:VolumeLabel.ActualHeight -gt 0) 'Percentage geometry invalid'
 $left=$script:VolumeLabel.TransformToAncestor($script:PlaybackBar).Transform([Windows.Point]::new(0,0)).X
 Assert ($left -ge 0 -and $left+42 -le $script:PlaybackBar.ActualWidth) 'Percentage overflows minimum width'
 $bitmap=[Windows.Media.Imaging.RenderTargetBitmap]::new($width,$height,96,96,[Windows.Media.PixelFormats]::Pbgra32);$bitmap.Render($visual)
 $encoder=[Windows.Media.Imaging.PngBitmapEncoder]::new();$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($bitmap))
 $stream=[IO.File]::Create((Join-Path $TestRoot $name));try{$encoder.Save($stream)}finally{$stream.Dispose()}
}
$realMedia=$script:Media
Near $realMedia.Volume 1 'Explicit initial WPF volume'
$helper=[Windows.Controls.MediaElement].GetField('_helper',[Reflection.BindingFlags]'Instance,NonPublic').GetValue($realMedia)
$playerField=$helper.GetType().GetFields([Reflection.BindingFlags]'Instance,NonPublic')|Where-Object{$_.FieldType -eq [Windows.Media.MediaPlayer]}|Select-Object -First 1
Assert ($null -ne $playerField) 'Underlying player unavailable'
Near ($playerField.GetValue($helper).Volume) 1 'Underlying player initial volume'
Assert ($null -eq $realMedia.Source) 'Source opened before preparation'
Start-EditorAudioPreparation;$session=$script:audioPrepareSession;$pending=$script:audioPrepareProcess
Assert ($script:workerCount -eq 1 -and $script:sourceCount -eq 0) 'Preparation opens a source or multiple workers'
Assert ($script:audioPreparationPending -and -not $script:Header.IsEnabled -and -not $script:TimelinePanel.IsEnabled -and $script:CloseWindowBtn.IsEnabled) 'Preparation controls/close gate'
Assert ($script:NoVideo.Visibility -eq 'Visible' -and $script:CenterPlayBtn.Visibility -eq 'Collapsed') 'Preparing text and play overlap'
Assert ($script:workerInfo.RedirectStandardInput -and -not $script:workerInfo.UseShellExecute -and $script:workerInfo.CreateNoWindow) 'Preparation process flags'
$request=[IO.File]::ReadAllText($script:audioPrepareJob)|ConvertFrom-Json
Assert ($request.source -eq $video -and $request.output -eq (Join-Path $script:audioPrepareDirectory 'proxy.mp4')) 'Preparation IPC paths'
Start-EditorAudioPreparation;Poll-EditorAudioPreparation
Assert ($script:workerCount -eq 1 -and $script:sourceCount -eq 0) 'Repeated Loaded/Poll started extra preparation'
Render-Evidence 760 600 'preparing-760.png'
$script:duration=12;Begin-Export $false;Assert ($script:exportCount -eq 0) 'Export allowed while preparing';$script:duration=0
$ready=New-ReadyResult
foreach($field in @('sourceBytes','sourceModTimeNanos','policyVersion','source','playbackPath','baseGain','maxGain','duration')){
 $bad=$ready|ConvertTo-Json|ConvertFrom-Json
 switch($field){sourceBytes{$bad.sourceBytes++};sourceModTimeNanos{$bad.sourceModTimeNanos++};policyVersion{$bad.policyVersion=9};source{$bad.source=Join-Path $TestRoot 'wrong.mp4'};playbackPath{$bad.playbackPath=Join-Path $TestRoot 'outside.mp4'};baseGain{$bad.baseGain=9};maxGain{$bad.maxGain=7.999};duration{$bad.duration=0}}
 $rejected=$false;try{[void](Get-EditorAudioResult $bad)}catch{$rejected=$true};Assert $rejected ('Result validation '+$field)
}
Complete-EditorAudioPreparation $ready 'stale-session';Assert ($script:sourceCount -eq 0) 'Stale result opened source'
[IO.File]::WriteAllText($script:audioPrepareJob+'.result.json',($ready|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
$pending.HasExited=$true;Poll-EditorAudioPreparation
Assert ($pending.disposed -and $null -eq $script:audioPrepareProcess -and $script:sourceCount -eq 1) 'Ready result not committed once'
Near $script:Media.Volume .125 'Proxy default gain/base';Near $script:audioGain 1 'Logical default gain'
Assert ($script:VolumeLabel.Text -eq '100%' -and $script:Volume.ToolTip -eq '安全上限 800%') 'Safe maximum label'
Assert ($script:openedPath -eq $ready.playbackPath -and $null -eq $realMedia.Source) 'Fake recorder opened actual Source'
Complete-EditorAudioPreparation $ready $session;Assert ($script:sourceCount -eq 1) 'Duplicate result opened source twice'
$fake=[pscustomobject]@{NaturalDuration=[pscustomobject]@{HasTimeSpan=$true;TimeSpan=[TimeSpan]::FromSeconds(12.07)};NaturalVideoWidth=320;NaturalVideoHeight=180;HasAudio=$true;Volume=0.0;IsMuted=$false}
$fake|Add-Member ScriptMethod Pause {}; $script:Media=$fake
$phase=[ClipRecZoomPhase]::new();$phase.Start=0;$phase.End=12;$phase.Origin=0;$phase.S=[double[]]@(2,0,0,0);$phase.TX=[double[]]@(-.5,0,0,0);$phase.TY=[double[]]@(-.5,0,0,0)
$zoom=[ClipRecZoomModel]::new(320,180,12,0.000000001,2,[ClipRecZoomPhase[]]@($phase))
$script:positionPresenter.SetZoom($zoom,$script:ZoomCanvas);$script:zoomInitialized=$true
Initialize-EditorMedia
Near $script:duration 12 'Original duration replaced by proxy duration'
Assert ($script:mediaReady -and $script:waveCount -eq 1 -and $script:waveSource -eq $video) 'Original waveform source or ready state'
$script:Media=$realMedia;Sync-EditorAudioGain
$script:clips.Clear();$script:clips.Add([pscustomobject]@{Start=1.0;End=4.0});$script:clips.Add([pscustomobject]@{Start=6.0;End=10.0});$script:selected=1
$script:multiSelected.Clear();[void]$script:multiSelected.Add(1);$script:undo.Push('undo sentinel');$script:redo.Push('redo sentinel');$script:crop=@{x=.1;y=.1;w=.8;h=.8}
Sync-UI;$script:Media.Position=[TimeSpan]::FromSeconds(2.5);$script:Media.SpeedRatio=1.5;$script:playing=$true;$script:positionPresenter.NotifySeek(2.5)
$before=Snapshot;$undoCount=$script:undo.Count;$redoCount=$script:redo.Count;$crop=$script:crop;$transform=$script:Media.RenderTransform
Initialize-EditorMedia
Assert ((Snapshot) -eq $before -and $script:waveCount -eq 1 -and $script:selected -eq 1) 'Duplicate MediaOpened reset editing'
for($i=0;$i -lt 100;$i++){$script:Volume.Value=(($i*37)%801)/100.0}
Assert ($script:workerCount -eq 1 -and $script:sourceCount -eq 1) 'Slider spawned worker/reopened source'
Assert ((Snapshot) -eq $before -and $script:undo.Count -eq $undoCount -and $script:redo.Count -eq $redoCount -and [object]::ReferenceEquals($crop,$script:crop)) 'Slider mutated clips/history/crop'
Assert ($script:selected -eq 1 -and $script:multiSelected.Contains(1) -and $script:playing -and $script:positionPresenter.HasPendingSeek -and [object]::ReferenceEquals($transform,$script:Media.RenderTransform)) 'Slider mutated playback/F2/selection'
Near $script:Media.Position.TotalSeconds 2.5 'Slider moved seek';Near $script:Media.SpeedRatio 1.5 'Slider changed speed'
foreach($g in @(0.0,1.0,8.0)){$script:Volume.Value=$g;Near $script:audioGain $g 'Logical gain';Near $script:Media.Volume ($g/8) 'Linear player volume'}
$script:Volume.Value=2.37
$click=[Windows.RoutedEventArgs]::new([Windows.Controls.Button]::ClickEvent);$script:MuteBtn.RaiseEvent($click)
Assert $script:Media.IsMuted 'Mute not applied';Near $script:audioGain 2.37 'Mute lost gain'
$script:MuteBtn.RaiseEvent($click);Assert (-not $script:Media.IsMuted) 'Unmute failed';Near $script:audioGain 2.37 'Unmute lost gain'
$oldCulture=[Threading.Thread]::CurrentThread.CurrentCulture
try {
 [Threading.Thread]::CurrentThread.CurrentCulture=[Globalization.CultureInfo]::GetCultureInfo('de-DE')
 foreach($copy in @($false,$true)){
  $script:Volume.Value=2.37;Begin-Export $copy;$job=$script:exportJob;$raw=[IO.File]::ReadAllText($job);$snapshot=$raw|ConvertFrom-Json
  Near $snapshot.gain 2.37 'Export gain snapshot';Assert ($snapshot.source -eq $video -and $raw -match '"gain":2\.37') 'Export original source/invariant number'
  $script:Volume.Value=4;Near (([IO.File]::ReadAllText($job)|ConvertFrom-Json).gain) 2.37 'Active job gain changed'
  $script:exportTimer.Stop();$script:exportProcess.Dispose();$script:exportProcess=$null;[IO.File]::Delete($job);Set-ExportButtonFeedback 'idle' $copy
 }
} finally {[Threading.Thread]::CurrentThread.CurrentCulture=$oldCulture}
$script:playing=$false;$script:Volume.Value=8;Update-PreviewState
Render-Evidence 760 600 'ready-800-760.png';Render-Evidence 1360 860 'ready-800-1360.png'
Fail-EditorMedia 'fake decoder failure';Initialize-EditorMedia
Assert (-not $script:mediaReady -and $script:NoVideo.Visibility -eq 'Visible' -and $script:CenterPlayBtn.Visibility -eq 'Collapsed' -and $script:sourceCount -eq 1) 'Decode failure retried or showed play'
Reset-Scenario;$beforeSources=$script:sourceCount;Start-EditorAudioPreparation;Complete-EditorAudioPreparation $null $script:audioPrepareSession
Assert ($script:sourceCount -eq $beforeSources+1 -and $script:openedPath -eq $video) 'Failure did not open original once'
Near $script:audioBaseGain 1 'Fallback base';Near $script:audioMaxGain 1 'Fallback maximum';Near $script:Media.Volume 1 'Fallback actual volume'
Complete-EditorAudioPreparation $ready $script:audioPrepareSession;Assert ($script:sourceCount -eq $beforeSources+1) 'Late failed-worker result reopened source'
Reset-Scenario;$script:launchFailure=$true;$beforeSources=$script:sourceCount;Start-EditorAudioPreparation
Assert ($script:sourceCount -eq $beforeSources+1 -and -not $script:audioPreparationPending) 'Launch failure not recovered'
Reset-Scenario;Start-EditorAudioPreparation;$noAudio=New-ReadyResult 1 $false;Complete-EditorAudioPreparation $noAudio $script:audioPrepareSession
$script:Media=$fake;$fake.HasAudio=$false;Initialize-EditorMedia;$script:Media=$realMedia
Assert (-not $script:Volume.IsEnabled -and -not $script:MuteBtn.IsEnabled -and $script:audioBaseGain -eq 1) 'No-audio controls enabled'
Reset-Scenario;Start-EditorAudioPreparation;$script:audioPrepareWatch=[pscustomobject]@{Elapsed=[TimeSpan]::FromSeconds(61)};$beforeSources=$script:sourceCount
Poll-EditorAudioPreparation;Assert ($script:sourceCount -eq $beforeSources+1 -and -not $script:audioPreparationPending) 'Timeout fallback failed'
Reset-Scenario;Start-EditorAudioPreparation;$late=New-ReadyResult;$closingWorker=$script:audioPrepareProcess;$closingSession=$script:audioPrepareSession;$owned=$script:audioPrepareDirectory;$beforeSources=$script:sourceCount
$script:window.Close();Complete-EditorAudioPreparation $late $closingSession;Poll-EditorAudioPreparation;Initialize-EditorMedia
Assert ($script:editorClosing -and $closingWorker.disposed -and $script:cancelCount -gt 0 -and $script:waitCount -gt 0) 'Close skipped cooperative EOF/wait/dispose'
Assert ($script:sourceCount -eq $beforeSources -and -not [IO.Directory]::Exists($owned)) 'Close accepted late result or leaked owned directory'
Assert ([IO.File]::ReadAllText($video) -eq 'owned source sentinel') 'Original source changed'
Assert ($null -eq $realMedia.Source -and -not $script:window.IsVisible -and [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -eq [IntPtr]::Zero) 'Test opened media/native window'
Assert (-not $script:audioPrepareTimer.IsEnabled -and -not $script:positionPresenter.IsRunning) 'Close left UI timers/rendering active'
$result=[pscustomobject]@{checks=$script:checks;workers=$script:workerCount;sourceCommits=$script:sourceCount;exports=$script:exportCount;cancelCalls=$script:cancelCount;waitCalls=$script:waitCount;nativeWindow=$false;actualMediaSource=$false;playback=$false}
[IO.File]::WriteAllText((Join-Path $TestRoot 'result.json'),($result|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
Write-Output ('PASS: '+$script:checks+' audio UI assertions; fake workers/source only, no playback, native window, capture or clipboard write.')
