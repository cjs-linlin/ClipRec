function Read-EditorZoom([string]$video,[string]$exe) {
  $sidecar=[IO.Path]::ChangeExtension($video,'.events.json')
  if(-not [IO.File]::Exists($sidecar)){return @{model=$null;warning=''}}
  $job=[IO.Path]::GetTempFileName();$output=$job+'.zoom.json';$process=$null
  try {
    [IO.File]::WriteAllText($job,(@{source=$video;output=$output}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
    $info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=$exe;$info.Arguments='--zoom-model "'+$job+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
    $process=[Diagnostics.Process]::Start($info)
    if(-not $process.WaitForExit(10000)){$process.Kill();[void]$process.WaitForExit(1000);throw '读取放大事件超时。'}
    if($process.ExitCode -ne 0 -or -not [IO.File]::Exists($output)){throw '无法验证放大事件。'}
    $result=[IO.File]::ReadAllText($output)|ConvertFrom-Json
    $p=$result.program
    if(-not $p.phases -or $p.phases.Count -eq 0){return @{model=$null;warning=[string]$result.warning}}
    $phases=[Collections.Generic.List[ClipRecZoomPhase]]::new()
    foreach($item in $p.phases){
      $phases.Add([ClipRecZoomPhase]::FromBinary64([string[]]$item.binary64))
    }
    $exactDuration=[ClipRecZoomPhase]::Decode([string]$p.binary64[0]);$exactEpsilon=[ClipRecZoomPhase]::Decode([string]$p.binary64[1])
    return @{model=[ClipRecZoomModel]::new($p.width,$p.height,$exactDuration,$exactEpsilon,$p.spec.dimensionQuantum,$phases.ToArray());warning=[string]$result.warning}
  } catch {return @{model=$null;warning='放大效果已停用：'+$_.Exception.Message}}
  finally {
    if($process){$process.Dispose()}
    foreach($path in @($job,$output,($job+'.error.txt'))){try{if([IO.File]::Exists($path)){[IO.File]::Delete($path)}}catch{}}
  }
}

function Read-EditorExportWarning([string]$job) {
  $path=$job+'.warning.txt'
  if(-not [IO.File]::Exists($path)){return ''}
  try {return [IO.File]::ReadAllText($path,[Text.Encoding]::UTF8).Trim()}
  catch {return '无法读取导出提示，请查看导出日志。'}
}

# Startup polls these tasks without waiting on the WPF UI thread. The host can
# prepare a model while PowerShell itself is starting.
function Start-EditorZoomRead([string]$video,[string]$exe,[string]$readyPath='') {
  $task=@{process=$null;job='';output=$readyPath;video=$video;watch=[Diagnostics.Stopwatch]::StartNew();complete=$false;model=$null;warning='';ownsOutput=(-not $readyPath)}
  if(-not [IO.File]::Exists([IO.Path]::ChangeExtension($video,'.events.json'))){$task.complete=$true;return $task}
  if($readyPath){return $task}
  try {
    $task.job=[IO.Path]::GetTempFileName();$task.output=$task.job+'.zoom.json'
    [IO.File]::WriteAllText($task.job,(@{source=$video;output=$task.output}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
    $info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=$exe;$info.Arguments='--zoom-model "'+$task.job+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
    $task.process=[Diagnostics.Process]::Start($info)
  } catch {$task.complete=$true;$task.warning='放大效果已停用：'+$_.Exception.Message;Close-EditorZoomRead $task}
  return $task
}

function Close-EditorZoomRead($task) {
  if($null -eq $task){return}
  if($task.process){try{if(-not $task.process.HasExited){$task.process.Kill()};$task.process.Dispose()}catch{};$task.process=$null}
  if($task.ownsOutput){foreach($path in @($task.job,$task.output,($task.job+'.error.txt'))){try{if($path -and [IO.File]::Exists($path)){[IO.File]::Delete($path)}}catch{}}}
}

function Receive-EditorZoomRead($task) {
  if($task.complete){return $true}
  if($task.process -and -not $task.process.HasExited -and $task.watch.Elapsed.TotalSeconds -lt 10){return $false}
  if(-not $task.process -and -not [IO.File]::Exists($task.output) -and -not [IO.File]::Exists($task.output+'.error.txt') -and $task.watch.Elapsed.TotalSeconds -lt 10){return $false}
  try {
    if($task.watch.Elapsed.TotalSeconds -ge 10){throw '读取放大事件超时。'}
    if($task.process -and $task.process.ExitCode -ne 0){throw '无法验证放大事件。'}
    if(-not [IO.File]::Exists($task.output)){throw '无法验证放大事件。'}
    $result=[IO.File]::ReadAllText($task.output)|ConvertFrom-Json
    if($result.source -and $result.source.bytes -gt 0){
      $actual=Get-Item -LiteralPath $task.video
      $nanos=([decimal]$actual.LastWriteTimeUtc.Ticks-621355968000000000)*100
      if($actual.Name -ne $result.source.name -or $actual.Length -ne $result.source.bytes -or $nanos -ne [decimal]$result.source.modTimeNanos){throw '视频身份已改变。'}
    }
    $p=$result.program;$task.warning=[string]$result.warning
    if($p.phases -and $p.phases.Count -gt 0){
      $phases=[Collections.Generic.List[ClipRecZoomPhase]]::new()
      foreach($item in $p.phases){$phases.Add([ClipRecZoomPhase]::FromBinary64([string[]]$item.binary64))}
      $duration=[ClipRecZoomPhase]::Decode([string]$p.binary64[0]);$epsilon=[ClipRecZoomPhase]::Decode([string]$p.binary64[1])
      $task.model=[ClipRecZoomModel]::new($p.width,$p.height,$duration,$epsilon,$p.spec.dimensionQuantum,$phases.ToArray())
    }
  } catch {$task.warning='放大效果已停用：'+$_.Exception.Message}
  finally {$task.complete=$true;Close-EditorZoomRead $task}
  return $true
}
