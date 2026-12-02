param(
  [Parameter(Mandatory=$true)][string]$TestRoot,
  [string]$AppRoot = '',
  [string]$VideoPath = '',
  [string]$BaselineRef = '',
  [switch]$MeasureOnly
)
$ErrorActionPreference='Stop'
if(-not $AppRoot){$AppRoot=Split-Path $PSScriptRoot}
if(-not $VideoPath){$VideoPath=Join-Path $AppRoot 'assets\demo.mp4'}
[void][IO.Directory]::CreateDirectory($TestRoot)
$watch=[Diagnostics.Stopwatch]::StartNew()
$path=Join-Path $AppRoot 'NativeEditor.ps1'
$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
$source=[IO.File]::ReadAllText($path)
if($BaselineRef){
  $source=(& git show ($BaselineRef+':src/app/NativeEditor.ps1')) -join "`n"
  if($LASTEXITCODE -ne 0){throw 'Cannot read startup baseline'}
  $watch.Restart()
  $ast=[Management.Automation.Language.Parser]::ParseInput($source,[ref]$tokens,[ref]$errors)
  if($errors){throw $errors[0]}
}
$trap=$ast.Find({param($node) $node -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$AppRoot.Replace("'","''")+"'"))
$startupArgs=@{VideoPath=$VideoPath;OutputDir=$TestRoot;ClipRecExe=(Join-Path $AppRoot 'ClipRec.exe');EditorConfigPath=(Join-Path $TestRoot 'settings.json')}
if(-not $BaselineRef){$startupArgs.StartupLog=Join-Path $TestRoot 'phases.jsonl'}
. ([scriptblock]::Create($source)) @startupArgs
$initializationMs=$watch.Elapsed.TotalMilliseconds
if($script:window.IsVisible -or [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -ne [IntPtr]::Zero){throw 'Startup test created a native window'}
$watch.Restart()
$zoom=Read-EditorZoom $VideoPath (Join-Path $AppRoot 'ClipRec.exe')
$zoomMs=$watch.Elapsed.TotalMilliseconds
$job=Join-Path $TestRoot 'wave-job.json';$out=Join-Path $TestRoot 'wave.json'
[IO.File]::WriteAllText($job,(@{source=$VideoPath;output=$out}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
$watch.Restart()
$info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=Join-Path $AppRoot 'ClipRec.exe';$info.Arguments='--wave "'+$job+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
$process=[Diagnostics.Process]::Start($info)
if(-not $process.WaitForExit(30000)){$process.Kill();throw 'Wave job timed out'}
if($process.ExitCode -ne 0){throw 'Wave job failed'}
$waveMs=$watch.Elapsed.TotalMilliseconds;$process.Dispose()
$result=@{scope='offline no-window; not actual stop-to-visible-window latency';initializationMs=$initializationMs;zoomJobMs=$zoomMs;waveJobMs=$waveMs;zoomWarning=$zoom.warning}
[IO.File]::WriteAllText((Join-Path $TestRoot 'startup-timing.json'),($result|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
$result|ConvertTo-Json -Compress
if(-not $MeasureOnly){
  if($script:mediaReady -or $script:mediaOpened){throw 'Unopened video marked ready'}
  Toggle-Play
  if($script:playing -or -not $script:pendingPlay){throw 'Playback was not gated before decoder initialization'}
  $script:pendingPlay=$false;$script:mediaOpened=$true;$script:buffering=$true
  Complete-EditorMediaWarmup
  if($script:mediaReady){throw 'Buffering video marked ready'}
  $script:buffering=$false;Complete-EditorMediaWarmup
  if(-not $script:mediaReady -or $script:NoVideo.Visibility -ne 'Collapsed'){throw 'Preroll did not release loading state'}
  $script:exportCopy=$true;Set-ExportButtonState 'busy'
  if($script:CopyActionLabel.Text -ne '复制中...' -or $script:SaveActionLabel.Text -ne '保存视频'){throw 'Copy inline loading state'}
  Set-ExportButtonState 'success'
  if($script:CopyActionLabel.Text -ne '✓ 已复制' -or $script:exportResetTimer.Interval.TotalMilliseconds -ne 1500){throw 'Copy completion/reset state'}
  $script:exportCopy=$false;Set-ExportButtonState 'busy'
  if($script:SaveActionLabel.Text -ne '保存中...'){throw 'Save inline loading state'}
  Set-ExportButtonState 'success'
  if($script:SaveActionLabel.Text -ne '✓ 已保存'){throw 'Save completion state'}
  Set-ExportButtonState 'idle'
  if($script:CopyBtn.MinWidth -ne 114 -or $script:SaveBtn.MinWidth -ne 114){throw 'Export button width is not fixed'}
  # A deliberately pending result verifies that the UI-side poll returns
  # immediately without launching a process, waiting or parsing partial JSON.
  $pendingVideo=Join-Path $TestRoot 'pending.mp4';[IO.File]::WriteAllBytes($pendingVideo,[byte[]]@(0))
  [IO.File]::WriteAllText([IO.Path]::ChangeExtension($pendingVideo,'.events.json'),'{}')
  $ready=Join-Path $TestRoot 'pending-model.json';$task=Start-EditorZoomRead $pendingVideo '' $ready
  $poll=[Diagnostics.Stopwatch]::StartNew()
  if(Receive-EditorZoomRead $task){throw 'Pending model completed prematurely'}
  if($poll.Elapsed.TotalMilliseconds -gt 100){throw 'UI model poll blocked'}
  [IO.File]::WriteAllText($ready,'{"program":{"phases":[]},"warning":""}')
  if(-not (Receive-EditorZoomRead $task) -or $task.warning){throw 'Async model result did not complete'}
  Close-EditorZoomRead $task
  if([Windows.Interop.WindowInteropHelper]::new($script:window).Handle -ne [IntPtr]::Zero){throw 'Lifecycle test created a native window'}
  Write-Output 'PASS: unopened/buffering playback gates, preroll lifecycle, asynchronous model polling, inline copy/save/reset states, fixed widths; no native window.'
}
$script:window.Close()
