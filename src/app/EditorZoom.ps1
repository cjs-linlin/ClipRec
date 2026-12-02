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
