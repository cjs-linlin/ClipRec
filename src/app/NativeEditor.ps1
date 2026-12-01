param(
  [Parameter(Mandatory=$true)][string]$VideoPath,
  [Parameter(Mandatory=$true)][string]$OutputDir,
  [Parameter(Mandatory=$true)][string]$ClipRecExe,
  [string]$ReadySignal = ''
)
$ErrorActionPreference = 'Stop'
trap {
  $message = ($_ | Out-String)
  $errorLog = Join-Path $env:TEMP 'ClipRec-editor-error.log'
  try { [System.IO.File]::WriteAllText($errorLog,$message) } catch {}
  try { [System.Windows.MessageBox]::Show(('剪辑窗口遇到错误。详细日志：'+$errorLog),'ClipRec') | Out-Null } catch {}
  exit 1
}
Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Xaml
Add-Type -AssemblyName System.Windows.Forms
try {
  $interopPath=Join-Path $PSScriptRoot 'ClipRec.Interop.dll'
  if([IO.File]::Exists($interopPath)){Add-Type -Path $interopPath;[void][ClipRecTaskbarIdentity]::SetCurrentProcessExplicitAppUserModelID('ClipRec.Editor.v02')}
} catch {}
. (Join-Path $PSScriptRoot 'JsonArray.ps1')
. (Join-Path $PSScriptRoot 'ClipModel.ps1')
. (Join-Path $PSScriptRoot 'CropModel.ps1')

if (-not [System.IO.File]::Exists($VideoPath)) {
  [System.Windows.MessageBox]::Show('原视频不存在。','ClipRec') | Out-Null
  exit 1
}
[System.IO.Directory]::CreateDirectory($OutputDir) | Out-Null
$layoutPath = Join-Path $PSScriptRoot 'EditorLayout.xaml'
$xaml = [System.IO.File]::ReadAllText($layoutPath, [System.Text.Encoding]::UTF8)

$reader = New-Object System.Xml.XmlNodeReader ([xml]$xaml)
$script:window = [System.Windows.Markup.XamlReader]::Load($reader)
$iconPath=Join-Path $PSScriptRoot 'ClipRec.ico'
if([IO.File]::Exists($iconPath)) {
  $decoder=[System.Windows.Media.Imaging.BitmapDecoder]::Create([Uri]::new($iconPath),[System.Windows.Media.Imaging.BitmapCreateOptions]::PreservePixelFormat,[System.Windows.Media.Imaging.BitmapCacheOption]::OnLoad)
  $script:window.Icon=$decoder.Frames[$decoder.Frames.Count-1]
}
$controlNames = @('FileTitle','Media','NoVideo','StartBtn','PlayBtn','Seek','Clock','Timeline','TimeLabel','SplitBtn','DeleteBtn','UndoBtn','RedoBtn','TrimStart','TrimEnd','TrimBtn','CopyBtn','SaveBtn','FolderBtn','Status','OutputLabel','Speed','ExportRange','Resolution','FrameRate','ChooseFolderBtn','Volume','ExportTab','InfoTab','ExportPanel','InfoPanel','VideoInfo','ExportSummary','TimelineScroll','CropBtn','TrimPanel','ZoomInBtn','ZoomOutBtn','FitBtn','RangeAllBtn','RangeSelectedBtn','MergeBtn','VideoSurface','CropOverlay','CropOutline','CropMove','CropResize','CropTop','CropBottom','CropLeft','CropRight','CropTools','CropRatio','CropReset','CropDone','TimeTrimToggle')
foreach ($name in $controlNames) {
  Set-Variable -Name $name -Scope Script -Value $script:window.FindName($name)
}
$script:FileTitle.Text = [System.IO.Path]::GetFileName($VideoPath)
$script:FileTitle.ToolTip = $VideoPath
$script:OutputLabel.Text = $OutputDir
$workArea = [System.Windows.SystemParameters]::WorkArea
$script:window.Width = [Math]::Max(700, [Math]::Min(1152, $workArea.Width - 24))
$script:window.Height = [Math]::Max(560, [Math]::Min(708, $workArea.Height - 24))
$script:duration = 0.0
$script:clips = New-Object 'System.Collections.Generic.List[object]'
$script:selected = 0
$script:multiSelected = New-Object 'System.Collections.Generic.HashSet[int]'
[void]$script:multiSelected.Add(0)
$script:undo = New-Object System.Collections.Stack
$script:redo = New-Object System.Collections.Stack
$script:playing = $false
$script:updatingSeek = $false
$script:exportProcess = $null
$script:exportJob = ''
$script:exportPath = ''
$script:exportCopy = $false
$script:playhead = $null
$script:trimDrag = $null
$script:OutputDir = $OutputDir
$script:wave = @()
$script:waveProcess = $null
$script:waveJob = ''
$script:wavePath = ''
$script:crop = $null
$script:timelineZoom = 1.0

function Set-Status([string]$message,[bool]$isError=$false) {
  $script:Status.Text = $message
  if ($isError) { $script:Status.Foreground = [System.Windows.Media.Brushes]::Salmon }
  else { $script:Status.Foreground = [System.Windows.Media.Brushes]::LightSteelBlue }
}
function Format-Time([double]$seconds) {
  if ($seconds -lt 0) {$seconds=0}
  $whole=[int][Math]::Floor($seconds)
  return ('{0:00}:{1:00}' -f ([int][Math]::Floor($whole / 60)),($whole % 60))
}
function Total-Duration {
  $sum=0.0
  foreach($c in $script:clips) { $sum += Get-ClipDuration $c }
  return [double]$sum
}
function Edit-To-Source([double]$position) {
  $remaining=$position
  foreach($c in $script:clips) {foreach($p in (Get-ClipParts $c)) {
    $length=[double]$p.End-[double]$p.Start
    if($remaining -lt $length) {return ([double]$p.Start + [Math]::Max(0.0,$remaining))}
    $remaining -= $length
  }}
  if ($script:clips.Count -gt 0) {return [double]$script:clips[$script:clips.Count-1].End}
  return 0.0
}
function Source-To-Edit([double]$source) {
  $elapsed=0.0
  foreach($c in $script:clips){foreach($p in (Get-ClipParts $c)){
    if($source -lt [double]$p.Start) {return $elapsed}
    if($source -le [double]$p.End) {return ($elapsed + $source - [double]$p.Start)}
    $elapsed += [double]$p.End-[double]$p.Start
  }}
  return $elapsed
}
function Seek-Source([double]$seconds) {
  try { $script:Media.Position = [TimeSpan]::FromSeconds([Math]::Max(0.0,[Math]::Min($script:duration,$seconds))) }
  catch { Set-Status '定位视频失败。' $true }
  Refresh-Position
}
function Snapshot {
  $items=@(foreach($c in $script:clips) { @{ Parts=@(foreach($p in (Get-ClipParts $c)){@{Start=[double]$p.Start;End=[double]$p.End}}) } })
  return (ConvertTo-Json -InputObject $items -Compress -Depth 5)
}
function Restore([string]$json) {
  $script:clips.Clear()
  $items=@(Read-JsonArray $json)
  foreach($c in $items){$script:clips.Add((New-ClipFromParts @($c.Parts)))}
  $script:selected=[Math]::Max(0,[Math]::Min($script:selected,$script:clips.Count-1))
  $script:multiSelected.Clear();[void]$script:multiSelected.Add($script:selected)
  Sync-UI
  if($script:clips.Count -gt 0) {Seek-Source ([double]$script:clips[$script:selected].Start)}
}
function Push-History {
  $script:undo.Push((Snapshot))
  $script:redo.Clear()
}
function Do-Undo {
  if ($script:undo.Count -eq 0) {return}
  $script:redo.Push((Snapshot))
  Restore ([string]$script:undo.Pop())
  Set-Status '已撤销'
}
function Do-Redo {
  if ($script:redo.Count -eq 0) {return}
  $script:undo.Push((Snapshot))
  Restore ([string]$script:redo.Pop())
  Set-Status '已重做'
}
function Brush([string]$hex) {
  return ([System.Windows.Media.BrushConverter]::new().ConvertFromString($hex))
}
function Render-Timeline {
  $script:Timeline.Children.Clear()
  $script:playhead=$null
  $total=Total-Duration
  if($total -le 0) {return}
  $width=[double]$script:Timeline.ActualWidth
  if($width -lt 80){$width=700}
  for($tick=0;$tick -le 6;$tick++){
    $mark=New-Object System.Windows.Controls.TextBlock
    $mark.Text=Format-Time ($total*$tick/6.0);$mark.FontSize=10;$mark.Foreground=Brush '#AFC4DE';$mark.IsHitTestVisible=$false
    [System.Windows.Controls.Canvas]::SetLeft($mark,[Math]::Max(0.0,[Math]::Min($width-38.0,$width*$tick/6.0)))
    [System.Windows.Controls.Canvas]::SetTop($mark,1)
    [void]$script:Timeline.Children.Add($mark)
  }
  $offset=0.0
  $selectedLeft=0.0
  $selectedWidth=0.0
  for($i=0;$i -lt $script:clips.Count;$i++){
    $c=$script:clips[$i]
    $len=Get-ClipDuration $c
    $w=($len/$total)*$width
    if($i -eq $script:selected){$selectedLeft=$offset;$selectedWidth=$w}
    $b=New-Object System.Windows.Controls.Border
    $b.Width=[Math]::Max(1.0,$w-2)
    $b.Height=49
    $b.Background= if ($script:multiSelected.Contains($i)) {Brush '#523344'} else {Brush '#19354D'}
    $b.BorderBrush=if ($script:multiSelected.Contains($i)) {Brush '#FF8199'} else {Brush '#496B89'}
    $b.BorderThickness=[System.Windows.Thickness]::new(1)
    $b.CornerRadius=[System.Windows.CornerRadius]::new(2)
    $b.Tag=$i
    $b.ToolTip=('片段 {0}  {1}—{2}' -f ($i+1),(Format-Time $c.Start),(Format-Time $c.End))
    $label=New-Object System.Windows.Controls.TextBlock
    $label.Text=('{0} · {1}' -f ($i+1),(Format-Time $len))
    $label.Foreground=Brush '#E4F4FF'
    $label.FontSize=11
    $label.HorizontalAlignment='Center'
    $label.VerticalAlignment='Center'
    $label.TextTrimming='CharacterEllipsis'
    $b.Child=$label
    [System.Windows.Controls.Canvas]::SetLeft($b,$offset+1)
    [System.Windows.Controls.Canvas]::SetTop($b,22)
    [void]$script:Timeline.Children.Add($b)
    $offset += $w
  }
  if($script:wave.Count -gt 0 -and $script:duration -gt 0){
    $maxWave=0.001
    foreach($v in $script:wave){$maxWave=[Math]::Max($maxWave,[double]$v)}
    $count=[Math]::Min(240,[Math]::Max(1,[int]($width/4)))
    for($i=0;$i -lt $count;$i++){
      $source=Edit-To-Source ($total*($i+0.5)/$count)
      $idx=[Math]::Min($script:wave.Count-1,[Math]::Max(0,[int][Math]::Floor(($source/$script:duration)*$script:wave.Count)))
      $h=[Math]::Max(2.0,38*[double]$script:wave[$idx]/$maxWave)
      $line=New-Object System.Windows.Shapes.Rectangle
      $line.Width=2;$line.Height=$h;$line.Fill=Brush '#26BFFF';$line.IsHitTestVisible=$false
      [System.Windows.Controls.Canvas]::SetLeft($line,($i*$width/$count))
      [System.Windows.Controls.Canvas]::SetTop($line,(46-$h/2))
      [void]$script:Timeline.Children.Add($line)
    }
  }
  foreach($edge in $(if($script:multiSelected.Count -eq 1){@('start','end')}else{@()})) {
    $thumb=New-Object System.Windows.Controls.Primitives.Thumb
    $thumb.Width=12; $thumb.Height=49
    $thumb.Background=Brush '#FF8199'
    $thumb.Cursor=[System.Windows.Input.Cursors]::SizeWE
    $thumb.Tag=$edge
    $thumb.ToolTip=if($edge -eq 'start'){'拖动裁剪片段开头'}else{'拖动裁剪片段结尾'}
    $left=if($edge -eq 'start'){$selectedLeft}else{$selectedLeft+$selectedWidth-12}
    [System.Windows.Controls.Canvas]::SetLeft($thumb,[Math]::Max(0.0,[Math]::Min($width-12,$left)))
    [System.Windows.Controls.Canvas]::SetTop($thumb,22)
    $thumb.Add_DragStarted({param($sender,$e)
      $clip=$script:clips[$script:selected]
      $script:Media.Pause();$script:playing=$false;$script:PlayBtn.Content='▶'
      $script:trimDrag=@{edge=[string]$sender.Tag;index=$script:selected;start=0.0;end=(Get-ClipDuration $clip);delta=0.0;scale=(Total-Duration)/[Math]::Max(1.0,$script:Timeline.ActualWidth)}
    })
    $thumb.Add_DragDelta({param($sender,$e)
      if($null -eq $script:trimDrag){return}
      $script:trimDrag.delta += $e.HorizontalChange
      $d=$script:trimDrag.delta*$script:trimDrag.scale
      if($script:trimDrag.edge -eq 'start'){$v=[Math]::Max($script:trimDrag.start,[Math]::Min($script:trimDrag.end-0.12,$script:trimDrag.start+$d));$script:TrimStart.Text=$v.ToString('0.000',[System.Globalization.CultureInfo]::InvariantCulture)}
      else{$v=[Math]::Min($script:trimDrag.end,[Math]::Max($script:trimDrag.start+0.12,$script:trimDrag.end+$d));$script:TrimEnd.Text=$v.ToString('0.000',[System.Globalization.CultureInfo]::InvariantCulture)}
      Set-Status ('松开鼠标应用裁剪：'+$v.ToString('0.000',[System.Globalization.CultureInfo]::InvariantCulture)+' 秒')
    })
    $thumb.Add_DragCompleted({param($sender,$e)
      if($null -eq $script:trimDrag){return}
      $drag=$script:trimDrag;$script:trimDrag=$null
      if($e.Canceled){Sync-UI;Set-Status '已取消裁剪';return}
      $script:selected=$drag.index
      $delta=$drag.delta*$drag.scale
      if([Math]::Abs($delta) -lt 0.001){Sync-UI;return}
      $clip=$script:clips[$drag.index]
      if($drag.edge -eq 'start'){$value=[Math]::Max($drag.start,[Math]::Min($drag.end-0.12,$drag.start+$delta));$changed=[Math]::Abs($value-$drag.start) -gt 0.001}
      else{$value=[Math]::Min($drag.end,[Math]::Max($drag.start+0.12,$drag.end+$delta));$changed=[Math]::Abs($value-$drag.end) -gt 0.001}
      if($changed){try{if($drag.edge -eq 'start'){$cut=Slice-Clip $clip $value $drag.end}else{$cut=Slice-Clip $clip 0.0 $value}}catch{Sync-UI;Set-Status $_.Exception.Message $true;return};Push-History;$script:clips[$drag.index]=$cut;Sync-UI;Seek-Source $script:clips[$drag.index].Start;Set-Status '已裁剪片段，可按 Ctrl+Z 撤销。'}else{Sync-UI}
    })
    [void]$script:Timeline.Children.Add($thumb)
  }
  $head=New-Object System.Windows.Shapes.Rectangle
  $head.Width=2
  $head.Height=54
  $head.Fill=Brush '#FFB865'
  $head.IsHitTestVisible=$false
  [System.Windows.Controls.Canvas]::SetLeft($head,0)
  [System.Windows.Controls.Canvas]::SetTop($head,19)
  [void]$script:Timeline.Children.Add($head)
  $script:playhead=$head
  Refresh-Position
}
function Refresh-Position {
  if ($script:duration -le 0 -or $script:clips.Count -eq 0) {return}
  $src=[double]$script:Media.Position.TotalSeconds
  $edited=[Math]::Max(0.0,[Math]::Min((Total-Duration),(Source-To-Edit $src)))
  $total=Total-Duration
  $script:Clock.Text=('{0} / {1}' -f (Format-Time $edited),(Format-Time $total))
  $script:updatingSeek=$true
  $script:Seek.Maximum=[Math]::Max($total,0.1)
  $script:Seek.Value=$edited
  $script:updatingSeek=$false
  if ($script:playhead -ne $null) {
    [System.Windows.Controls.Canvas]::SetLeft($script:playhead,([Math]::Max(0.0,$script:Timeline.ActualWidth-2)*$edited/[Math]::Max(0.1,$total)))
  }
}
function Sync-UI {
  if($script:clips.Count -eq 0){return}
  $script:selected=[Math]::Max(0,[Math]::Min($script:selected,$script:clips.Count-1))
  if($script:multiSelected.Count -eq 0){[void]$script:multiSelected.Add($script:selected)}
  $clip=$script:clips[$script:selected]
  $script:TrimStart.Text='0.000'
  $script:TrimEnd.Text=(Get-ClipDuration $clip).ToString('0.000',[System.Globalization.CultureInfo]::InvariantCulture)
  $rate=[double]::Parse([string]$script:Speed.SelectedItem.Tag,[System.Globalization.CultureInfo]::InvariantCulture)
  $exportDuration=Total-Duration
  if([string]$script:ExportRange.SelectedItem.Tag -eq 'selected'){$exportDuration=0.0;foreach($idx in $script:multiSelected){$exportDuration += Get-ClipDuration $script:clips[$idx]}}
  $script:TimeLabel.Text=('{0} 段  ·  导出 {1}' -f $script:clips.Count,(Format-Time ($exportDuration/$rate)))
  if($script:multiSelected.Count -gt 1){$script:TimeLabel.Text+=('  ·  已选 {0} 段' -f $script:multiSelected.Count)}
  $script:ExportSummary.Text=('▤  导出后视频   ·   时长 {0}' -f (Format-Time ($exportDuration/$rate)))
  $script:UndoBtn.IsEnabled=($script:undo.Count -gt 0)
  $script:RedoBtn.IsEnabled=($script:redo.Count -gt 0)
  $script:DeleteBtn.IsEnabled=($script:clips.Count -gt 1)
  $script:MergeBtn.IsEnabled=($script:clips.Count -gt 1)
  $script:TimeTrimToggle.IsEnabled=($script:multiSelected.Count -eq 1)
  if($script:multiSelected.Count -gt 1){$script:TrimPanel.Visibility='Collapsed'}
  Render-Timeline
}
function Merge-Adjacent {
  if($script:clips.Count -lt 2){Set-Status '至少需要两个片段才能合并。';return}
  if($script:multiSelected.Count -gt 1){
    $indices=@($script:multiSelected | Sort-Object)
    for($j=1;$j -lt $indices.Count;$j++){
      $a=[int]$indices[$j-1];$b=[int]$indices[$j]
      if($b -ne $a+1){Set-Status '请选择时间轴上相邻的片段，避免改变未选片段的顺序。' $true;return}
    }
    Push-History;$left=[int]$indices[0];$last=[int]$indices[-1];$parts=@(for($k=$left;$k -le $last;$k++){Get-ClipParts $script:clips[$k]});$script:clips[$left]=New-ClipFromParts $parts
    for($j=$last;$j -gt $left;$j--){$script:clips.RemoveAt($j)}
    $script:selected=$left;$script:multiSelected.Clear();[void]$script:multiSelected.Add($left)
    Sync-UI;Set-Status '已合并所选连续片段，可按 Ctrl+Z 撤销。';return
  }
  $i=$script:selected;$left=-1
  if($i -lt $script:clips.Count-1){$left=$i}else{$left=$i-1}
  Push-History
  $parts=@(Get-ClipParts $script:clips[$left];Get-ClipParts $script:clips[$left+1]);$script:clips[$left]=New-ClipFromParts $parts
  $script:clips.RemoveAt($left+1);$script:selected=$left
  $script:multiSelected.Clear();[void]$script:multiSelected.Add($left)
  Sync-UI
  Set-Status '已合并连续片段，可按 Ctrl+Z 撤销。'
}
function Split-At-Playhead {
  if($script:clips.Count -eq 0){return}
  $time=[double]$script:Media.Position.TotalSeconds
  for($i=0;$i -lt $script:clips.Count;$i++){
    $c=$script:clips[$i]
    $local=0.0;$found=$false
    foreach($p in (Get-ClipParts $c)){if($time -ge [double]$p.Start -and $time -le [double]$p.End){$local += $time-[double]$p.Start;$found=$true;break};$local += [double]$p.End-[double]$p.Start}
    $length=Get-ClipDuration $c
    if($found -and $local -gt 0.12 -and $local -lt ($length-0.12)){
      try{$left=Slice-Clip $c 0.0 $local;$right=Slice-Clip $c $local $length}catch{Set-Status $_.Exception.Message $true;return}
      Push-History
      $script:clips[$i]=$left;$script:clips.Insert($i+1,$right)
      $script:selected=$i+1
      $script:multiSelected.Clear();[void]$script:multiSelected.Add($script:selected)
      Sync-UI
      Set-Status '已分割。可选中多余片段后按 Delete 删除。'
      return
    }
  }
  Set-Status '请将播放头移到某个片段内部再分割。'
}
function Delete-Selected {
  $indices=@($script:multiSelected | Sort-Object -Descending)
  if($indices.Count -ge $script:clips.Count){Set-Status '至少保留一个片段；可以裁剪它的开头和结尾。';return}
  Push-History
  foreach($idx in $indices){$script:clips.RemoveAt([int]$idx)}
  $script:selected=[Math]::Min([int]($indices | Measure-Object -Minimum).Minimum,$script:clips.Count-1)
  $script:multiSelected.Clear();[void]$script:multiSelected.Add($script:selected)
  $seek=[double]$script:clips[$script:selected].Start
  Sync-UI
  Seek-Source $seek
  Set-Status '已删除片段。剩余片段将在导出时自动拼接。'
}
function Apply-Trim {
  if($script:clips.Count -eq 0){return}
  $style=[System.Globalization.NumberStyles]::Float
  $culture=[System.Globalization.CultureInfo]::InvariantCulture
  $start=0.0;$end=0.0
  if(-not [double]::TryParse($script:TrimStart.Text,$style,$culture,[ref]$start) -or -not [double]::TryParse($script:TrimEnd.Text,$style,$culture,[ref]$end)) {
    Set-Status '请输入合法的起止秒数，例如 2.5。' $true;return
  }
  $clip=$script:clips[$script:selected];$length=Get-ClipDuration $clip
  if($start -lt 0 -or $end -gt $length+0.000001 -or ($end-$start) -lt 0.12){
    Set-Status '范围不合法：按当前片段内的秒数输入，且需保留至少 0.12 秒。' $true;return
  }
  try{$cut=Slice-Clip $clip $start $end}catch{Set-Status $_.Exception.Message $true;return}
  Push-History
  $script:clips[$script:selected]=$cut
  Sync-UI
  Seek-Source $script:clips[$script:selected].Start
  Set-Status '已裁剪当前片段。'
}
function Toggle-Play {
  if ($script:duration -le 0) {return}
  if($script:playing){$script:Media.Pause();$script:playing=$false;$script:PlayBtn.Content='▶';return}
  $t=[double]$script:Media.Position.TotalSeconds
  $inside=$false
  foreach($c in $script:clips){foreach($p in (Get-ClipParts $c)){if($t -ge [double]$p.Start -and $t -lt ([double]$p.End-0.04)){$inside=$true;break}};if($inside){break}}
  if(-not $inside){Seek-Source ([double]$script:clips[0].Start)}
  $script:Media.Play();$script:playing=$true;$script:PlayBtn.Content='Ⅱ'
}
function Begin-Export([bool]$copy) {
  if($script:duration -le 0){Set-Status '视频还未加载完成。' $true;return}
  if($script:exportProcess -ne $null -and -not $script:exportProcess.HasExited){Set-Status '正在生成 MP4，请勿重复点击。';return}
  $script:SaveBtn.IsEnabled=$false
  $script:CopyBtn.IsEnabled=$false
  $script:exportCopy=$copy
  $stamp=[DateTime]::Now.ToString('yyyyMMdd-HHmmss-fff')
  $script:exportPath=[System.IO.Path]::Combine($OutputDir,('ClipRec-'+$stamp+'.mp4'))
  $script:exportJob=[System.IO.Path]::Combine([System.IO.Path]::GetTempPath(),('ClipRec-'+[Guid]::NewGuid().ToString('N')+'.json'))
  $segs=if([string]$script:ExportRange.SelectedItem.Tag -eq 'selected'){@(foreach($idx in ($script:multiSelected | Sort-Object)){foreach($p in (Get-ClipParts $script:clips[$idx])){@{start=[double]$p.Start;end=[double]$p.End}}})}else{@(foreach($c in $script:clips){foreach($p in (Get-ClipParts $c)){@{start=[double]$p.Start;end=[double]$p.End}}})}
  $segs=@($segs)
  $rate=[double]::Parse([string]$script:Speed.SelectedItem.Tag,[System.Globalization.CultureInfo]::InvariantCulture)
  $data=@{source=$VideoPath;output=$script:exportPath;segments=$segs;speed=$rate;height=[int]$script:Resolution.SelectedItem.Tag;fps=[int]$script:FrameRate.SelectedItem.Tag;crop=$script:crop}|ConvertTo-Json -Depth 5 -Compress
  $utf8=New-Object System.Text.UTF8Encoding($false)
  [System.IO.File]::WriteAllText($script:exportJob,$data,$utf8)
  $info=New-Object System.Diagnostics.ProcessStartInfo
  $info.FileName=$ClipRecExe
  $info.Arguments='--render "'+$script:exportJob+'"'
  $info.UseShellExecute=$false
  $info.CreateNoWindow=$true
  try {
    $script:exportProcess=New-Object System.Diagnostics.Process
    $script:exportProcess.StartInfo=$info
    if(-not $script:exportProcess.Start()){throw '导出子进程无法启动'}
    Set-Status '正在生成 MP4… 根据片段长度可能需要一些时间。'
    $script:exportTimer.Start()
  } catch {
    $script:SaveBtn.IsEnabled=$true;$script:CopyBtn.IsEnabled=$true
    if($null -ne $script:exportProcess){try{$script:exportProcess.Dispose()}catch{};$script:exportProcess=$null}
    if($script:exportJob -and [IO.File]::Exists($script:exportJob)){try{[IO.File]::Delete($script:exportJob)}catch{}}
    Set-Status ('导出启动失败：'+$_.Exception.Message) $true
  }
}

$script:timer=New-Object System.Windows.Threading.DispatcherTimer
$script:timer.Interval=[TimeSpan]::FromMilliseconds(120)
$script:timer.Add_Tick({
  if($script:duration -le 0){return}
  if($script:playing) {
    $t=[double]$script:Media.Position.TotalSeconds
    $inside=$false
    $playParts=@(foreach($clip in $script:clips){Get-ClipParts $clip})
    for($i=0;$i -lt $playParts.Count;$i++){
      $c=$playParts[$i]
      if($t -lt ([double]$c.Start-0.02)){Seek-Source ([double]$c.Start);$inside=$true;break}
      if($t -ge ([double]$c.Start-0.02) -and $t -lt ([double]$c.End-0.05)){$inside=$true;break}
      if($t -ge ([double]$c.End-0.05) -and ($i -eq $playParts.Count-1 -or $t -lt [double]$playParts[$i+1].Start)) {
        if($i -lt $playParts.Count-1) {Seek-Source ([double]$playParts[$i+1].Start)}
        else {$script:Media.Pause();$script:playing=$false;$script:PlayBtn.Content='▶'}
        $inside=$true;break
      }
    }
    if(-not $inside -and $t -gt [double]$playParts[$playParts.Count-1].End) {
      $script:Media.Pause();$script:playing=$false;$script:PlayBtn.Content='▶'
    }
  }
  Refresh-Position
})
$script:exportTimer=New-Object System.Windows.Threading.DispatcherTimer
$script:exportTimer.Interval=[TimeSpan]::FromMilliseconds(220)
$script:exportTimer.Add_Tick({
  if($script:exportProcess -eq $null){return}
  if(-not $script:exportProcess.HasExited){return}
  $script:exportTimer.Stop()
  $script:SaveBtn.IsEnabled=$true;$script:CopyBtn.IsEnabled=$true
  $code=$script:exportProcess.ExitCode
  if($code -eq 0 -and [System.IO.File]::Exists($script:exportPath)) {
    if ($script:exportCopy) {
      try {
        $collection=New-Object System.Collections.Specialized.StringCollection
        [void]$collection.Add($script:exportPath)
        [System.Windows.Clipboard]::SetFileDropList($collection)
        Set-Status ('✓ 已复制视频文件，可到聊天软件 Ctrl+V 粘贴。视频保留在 '+$OutputDir)
      }catch{Set-Status ('已保存 MP4，但复制失败：'+$_.Exception.Message) $true}
    } else {Set-Status ('✓ 已保存 MP4：'+$script:exportPath)}
  } else {
    $details='';$errorFile=$script:exportJob+'.error.txt'
    if([System.IO.File]::Exists($errorFile)){$details=[System.IO.File]::ReadAllText($errorFile)}
    Set-Status ('导出失败：'+$details) $true
  }
  try{[System.IO.File]::Delete($script:exportJob);[System.IO.File]::Delete($script:exportJob+'.error.txt')}catch{}
  $script:exportProcess.Dispose();$script:exportProcess=$null
})
$script:waveTimer=New-Object System.Windows.Threading.DispatcherTimer
$script:waveTimer.Interval=[TimeSpan]::FromMilliseconds(300)
$script:waveTimer.Add_Tick({
  if($null -eq $script:waveProcess -or -not $script:waveProcess.HasExited){return}
  $script:waveTimer.Stop()
  if($script:waveProcess.ExitCode -eq 0 -and [IO.File]::Exists($script:wavePath)){
    try {$script:wave=@(Read-JsonArray ([IO.File]::ReadAllText($script:wavePath))); if($script:wave.Count -gt 0){Render-Timeline}}catch{$script:wave=@();Set-Status '波形加载失败，仍可继续剪辑。' $true}
  } else {Set-Status '波形提取失败，仍可继续剪辑。' $true}
  $script:waveProcess.Dispose();$script:waveProcess=$null
  foreach($p in @($script:waveJob,$script:wavePath,($script:waveJob+'.error.txt'))){if($p -and [IO.File]::Exists($p)){try{[IO.File]::Delete($p)}catch{}}}
})

$script:Media.Add_MediaOpened({
  $script:Media.Pause()
  $script:playing=$false
  if(-not $script:Media.NaturalDuration.HasTimeSpan) {Set-Status '无法读取视频时长。' $true;return}
  $script:duration=[double]$script:Media.NaturalDuration.TimeSpan.TotalSeconds
  if($script:duration -le 0) {Set-Status '视频长度无效。' $true;return}
  $size=[Math]::Round((Get-Item -LiteralPath $VideoPath).Length/1MB,1)
  $script:VideoInfo.Text=('文件：{0}`n分辨率：{1} × {2}`n原始时长：{3}`n大小：{4} MB' -f [IO.Path]::GetFileName($VideoPath),$script:Media.NaturalVideoWidth,$script:Media.NaturalVideoHeight,(Format-Time $script:duration),$size).Replace('`n',"`n")
  $script:clips.Clear()
  $script:clips.Add([pscustomobject]@{Start=0.0;End=$script:duration})
  $script:selected=0;$script:multiSelected.Clear();[void]$script:multiSelected.Add(0)
  $script:NoVideo.Visibility='Collapsed'
  Sync-UI
  $script:timer.Start()
  try {
    $script:waveJob=[IO.Path]::Combine([IO.Path]::GetTempPath(),('ClipRec-wave-'+[Guid]::NewGuid().ToString('N')+'.json'))
    $script:wavePath=$script:waveJob+'.result.json'
    $waveData=@{source=$VideoPath;output=$script:wavePath}|ConvertTo-Json -Compress
    [IO.File]::WriteAllText($script:waveJob,$waveData,[Text.UTF8Encoding]::new($false))
    $info=New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName=$ClipRecExe;$info.Arguments='--wave "'+$script:waveJob+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
    $script:waveProcess=New-Object System.Diagnostics.Process;$script:waveProcess.StartInfo=$info
    if($script:waveProcess.Start()){$script:waveTimer.Start()}
  } catch {Set-Status '波形提取无法启动，仍可继续剪辑。' $true}
  Set-Status '就绪。单击时间轴定位；S 分割，Delete 删除片段，Ctrl+Z 撤销。'
})
$script:Media.Add_MediaFailed({param($sender,$e) Set-Status ('无法播放视频：'+$e.ErrorException.Message) $true})
$script:PlayBtn.Add_Click({Toggle-Play})
$script:StartBtn.Add_Click({if($script:clips.Count -gt 0){$script:Media.Pause();$script:playing=$false;$script:PlayBtn.Content='▶';Seek-Source ([double]$script:clips[0].Start)}})
$script:Seek.Add_ValueChanged({if(-not $script:updatingSeek -and $script:duration -gt 0 -and $script:clips.Count -gt 0){Seek-Source (Edit-To-Source ([double]$script:Seek.Value))}})
$script:Timeline.Add_SizeChanged({if($script:clips.Count -gt 0){Render-Timeline}})
function Update-TimelineZoom {
  $viewport=[Math]::Max(100.0,[double]$script:TimelineScroll.ViewportWidth-2.0)
  $script:Timeline.Width=$viewport*$script:timelineZoom
}
$script:TimelineScroll.Add_SizeChanged({Update-TimelineZoom})
$script:ZoomInBtn.Add_Click({$script:timelineZoom=[Math]::Min(8.0,$script:timelineZoom*1.5);Update-TimelineZoom})
$script:ZoomOutBtn.Add_Click({$script:timelineZoom=[Math]::Max(1.0,$script:timelineZoom/1.5);Update-TimelineZoom})
$script:FitBtn.Add_Click({$script:timelineZoom=1.0;Update-TimelineZoom;$script:TimelineScroll.ScrollToHorizontalOffset(0)})
function Refresh-CropOverlay {
  if($null -eq $script:crop){return}
  $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  if($null -eq $r){return}
  $x=$r.X+$script:crop.x*$r.W;$y=$r.Y+$script:crop.y*$r.H;$w=$script:crop.w*$r.W;$h=$script:crop.h*$r.H
  foreach($element in @($script:CropOutline,$script:CropMove)){$element.Width=$w;$element.Height=$h;[Windows.Controls.Canvas]::SetLeft($element,$x);[Windows.Controls.Canvas]::SetTop($element,$y)}
  [Windows.Controls.Canvas]::SetLeft($script:CropResize,($x+$w-20));[Windows.Controls.Canvas]::SetTop($script:CropResize,($y+$h-20))
  [Windows.Controls.Canvas]::SetLeft($script:CropTop,($x+$w/2-9));[Windows.Controls.Canvas]::SetTop($script:CropTop,$y)
  [Windows.Controls.Canvas]::SetLeft($script:CropBottom,($x+$w/2-9));[Windows.Controls.Canvas]::SetTop($script:CropBottom,($y+$h-18))
  [Windows.Controls.Canvas]::SetLeft($script:CropLeft,$x);[Windows.Controls.Canvas]::SetTop($script:CropLeft,($y+$h/2-9))
  [Windows.Controls.Canvas]::SetLeft($script:CropRight,($x+$w-18));[Windows.Controls.Canvas]::SetTop($script:CropRight,($y+$h/2-9))
}
function Refresh-CropPreview {
  if($null -eq $script:crop){$script:Media.Clip=$null;$script:Media.RenderTransform=[Windows.Media.Transform]::Identity;return}
  $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  if($null -eq $r){return}
  $t=Get-CropPreviewTransform $script:crop $r $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight
  $script:Media.Clip=New-Object Windows.Media.RectangleGeometry ([Windows.Rect]::new($t.ClipX,$t.ClipY,$t.ClipW,$t.ClipH))
  $matrix=[Windows.Media.Matrix]::new($t.Scale,0,0,$t.Scale,$t.X,$t.Y)
  $script:Media.RenderTransform=New-Object Windows.Media.MatrixTransform $matrix
}
function Reset-Crop {
  if($script:Media.NaturalVideoWidth -le 0 -or $script:Media.NaturalVideoHeight -le 0){return}
  $ratio=[double]::Parse([string]$script:CropRatio.SelectedItem.Tag,[Globalization.CultureInfo]::InvariantCulture)
  $script:crop=New-CropForRatio $ratio $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  Refresh-CropOverlay
}
$script:CropBtn.Add_Click({
  if($script:duration -le 0){Set-Status '视频尚未加载，无法裁剪画面。' $true;return}
  $script:Media.Clip=$null;$script:Media.RenderTransform=[Windows.Media.Transform]::Identity
  if($null -eq $script:crop){Reset-Crop}
  $script:CropOverlay.Visibility='Visible';$script:CropTools.Visibility='Visible';Refresh-CropOverlay
  Set-Status '拖动框内移动，拖动上下左右或右下角调整画面大小。'
})
$script:CropRatio.Add_SelectionChanged({if($script:CropOverlay.Visibility -eq 'Visible'){Reset-Crop}})
$script:CropReset.Add_Click({$script:CropRatio.SelectedIndex=0;Reset-Crop;Set-Status '已恢复完整画面。'})
$script:CropDone.Add_Click({$script:CropOverlay.Visibility='Collapsed';$script:CropTools.Visibility='Collapsed';Refresh-CropPreview;$script:CropBtn.Content=if($script:crop.x -eq 0 -and $script:crop.y -eq 0 -and $script:crop.w -eq 1 -and $script:crop.h -eq 1){'画面裁剪'}else{'画面裁剪 ✓'};Set-Status '预览和导出使用当前画面裁剪。'})
$script:VideoSurface.Add_SizeChanged({if($script:CropOverlay.Visibility -eq 'Visible'){Refresh-CropOverlay}else{Refresh-CropPreview}})
$script:CropMove.Add_DragDelta({param($sender,$e)
  $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  if($null -eq $r -or $null -eq $script:crop){return}
  $script:crop=Move-Crop $script:crop ($e.HorizontalChange/$r.W) ($e.VerticalChange/$r.H);Refresh-CropOverlay
})
$script:CropResize.Add_DragDelta({param($sender,$e)
  $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  if($null -eq $r -or $null -eq $script:crop){return}
  $ratio=[double]::Parse([string]$script:CropRatio.SelectedItem.Tag,[Globalization.CultureInfo]::InvariantCulture)
  $script:crop=Resize-Crop $script:crop ($e.HorizontalChange/$r.W) ($e.VerticalChange/$r.H) $ratio $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight;Refresh-CropOverlay
})
foreach($item in @(@($script:CropTop,'top'),@($script:CropBottom,'bottom'),@($script:CropLeft,'left'),@($script:CropRight,'right'))){
  $thumb=$item[0];$thumb.Tag=$item[1]
  $thumb.Add_DragDelta({param($sender,$e)
    $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
    if($null -eq $r -or $null -eq $script:crop){return}
    $ratio=[double]::Parse([string]$script:CropRatio.SelectedItem.Tag,[Globalization.CultureInfo]::InvariantCulture)
    $script:crop=Resize-CropEdge $script:crop ([string]$sender.Tag) ($e.HorizontalChange/$r.W) ($e.VerticalChange/$r.H) $ratio $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
    Refresh-CropOverlay
  })
}
$script:TimeTrimToggle.Add_Click({if($script:TrimPanel.Visibility -eq 'Visible'){$script:TrimPanel.Visibility='Collapsed'}else{$script:TrimPanel.Visibility='Visible'}})
$script:Volume.Add_ValueChanged({$script:Media.Volume=[double]$script:Volume.Value})
$script:ExportTab.Add_Click({$script:ExportPanel.Visibility='Visible';$script:InfoPanel.Visibility='Collapsed';$script:ExportTab.Background=Brush '#124184';$script:InfoTab.Background=Brush '#14243B'})
$script:InfoTab.Add_Click({$script:ExportPanel.Visibility='Collapsed';$script:InfoPanel.Visibility='Visible';$script:ExportTab.Background=Brush '#14243B';$script:InfoTab.Background=Brush '#124184'})
function Select-Clip([int]$index,[bool]$extend) {
  if(-not $extend){$script:multiSelected.Clear();[void]$script:multiSelected.Add($index);$script:selected=$index;return}
  if($script:multiSelected.Contains($index)){
    if($script:multiSelected.Count -gt 1){[void]$script:multiSelected.Remove($index);$script:selected=[int](@($script:multiSelected | Sort-Object)[0])}
  }else{[void]$script:multiSelected.Add($index);$script:selected=$index}
}
$script:Timeline.Add_PreviewMouseLeftButtonDown({param($sender,$e)
  if($script:clips.Count -le 0){return}
  $node=$e.OriginalSource
  while($null -ne $node -and $node -ne $script:Timeline){
    if($node -is [System.Windows.Controls.Primitives.Thumb]){return}
    $node=[System.Windows.Media.VisualTreeHelper]::GetParent($node)
  }
  $p=$e.GetPosition($script:Timeline)
  $ratio=[Math]::Min(1.0,[Math]::Max(0.0,$p.X/[Math]::Max(1.0,$script:Timeline.ActualWidth)))
  $position=(Total-Duration)*$ratio
  $remaining=$position
  for($i=0;$i -lt $script:clips.Count;$i++){
    $clip=$script:clips[$i];$length=Get-ClipDuration $clip
    if($remaining -le $length -or $i -eq $script:clips.Count-1){break}
    $remaining-=$length
  }
  $target=Edit-To-Source $position
  $ctrl=([System.Windows.Input.Keyboard]::Modifiers -band [System.Windows.Input.ModifierKeys]::Control) -ne 0
  Select-Clip $i $ctrl
  Sync-UI
  if(-not $ctrl){Seek-Source $target;Set-Status ('已定位到 '+(Format-Time $position)+'。按 S 分割当前片段。')}
  else {Set-Status ('已选中 '+$script:multiSelected.Count+' 个片段。按住 Ctrl 单击可增减选择。')}
  $e.Handled=$true
})
$script:SplitBtn.Add_Click({Split-At-Playhead})
$script:MergeBtn.Add_Click({Merge-Adjacent})
$script:DeleteBtn.Add_Click({Delete-Selected})
$script:UndoBtn.Add_Click({Do-Undo})
$script:RedoBtn.Add_Click({Do-Redo})
$script:TrimBtn.Add_Click({Apply-Trim})
$script:ExportRange.Add_SelectionChanged({
  if($script:ExportRange.SelectedIndex -eq 0){$script:RangeAllBtn.Background=Brush '#124184';$script:RangeAllBtn.BorderBrush=Brush '#00C8FF';$script:RangeSelectedBtn.Background=Brush '#1A304C';$script:RangeSelectedBtn.BorderBrush=Brush '#31516F'}
  else{$script:RangeSelectedBtn.Background=Brush '#124184';$script:RangeSelectedBtn.BorderBrush=Brush '#00C8FF';$script:RangeAllBtn.Background=Brush '#1A304C';$script:RangeAllBtn.BorderBrush=Brush '#31516F'}
  if($script:clips.Count -gt 0){Sync-UI}
})
$script:RangeAllBtn.Add_Click({$script:ExportRange.SelectedIndex=0})
$script:RangeSelectedBtn.Add_Click({$script:ExportRange.SelectedIndex=1})
$script:ChooseFolderBtn.Add_Click({
  $dialog=New-Object System.Windows.Forms.FolderBrowserDialog
  $dialog.Description='选择视频保存位置'
  $dialog.SelectedPath=$script:OutputDir
  try { if($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){$script:OutputDir=$dialog.SelectedPath;$script:OutputLabel.Text=$script:OutputDir;Set-Status '已更改保存位置。'} } finally {$dialog.Dispose()}
})
$script:Speed.Add_SelectionChanged({
  if($null -eq $script:Speed.SelectedItem){return}
  $rate=[double]::Parse([string]$script:Speed.SelectedItem.Tag,[System.Globalization.CultureInfo]::InvariantCulture)
  $script:Media.SpeedRatio=$rate
  if($script:clips.Count -gt 0){Sync-UI}
  Set-Status ('播放和导出倍速：'+$rate.ToString([System.Globalization.CultureInfo]::InvariantCulture)+'×')
})
$script:SaveBtn.Add_Click({Begin-Export $false})
$script:CopyBtn.Add_Click({Begin-Export $true})
$script:FolderBtn.Add_Click({Start-Process -FilePath explorer.exe -ArgumentList ('"'+$OutputDir+'"')})
$script:window.Add_PreviewKeyDown({param($sender,$e)
  $focus=[System.Windows.Input.Keyboard]::FocusedElement
  if($focus -is [System.Windows.Controls.TextBox]){return}
  $ctrl=([System.Windows.Input.Keyboard]::Modifiers -band [System.Windows.Input.ModifierKeys]::Control) -ne 0
  if($ctrl -and $e.Key -eq 'Z'){Do-Undo;$e.Handled=$true}
  elseif($ctrl -and $e.Key -eq 'Y'){Do-Redo;$e.Handled=$true}
  elseif(-not $ctrl -and $e.Key -eq 'S'){Split-At-Playhead;$e.Handled=$true}
  elseif(-not $ctrl -and $e.Key -eq 'Delete'){Delete-Selected;$e.Handled=$true}
  elseif(-not $ctrl -and $e.Key -eq 'Space'){Toggle-Play;$e.Handled=$true}
})
$script:window.Add_Loaded({
  try {
    Update-TimelineZoom
    $script:Media.Source=[Uri]::new([System.IO.Path]::GetFullPath($VideoPath))
    $script:Media.Play() # force asynchronous open; MediaOpened pauses at first frame
  }
  catch{Set-Status ('无法加载视频：'+$_.Exception.Message) $true}
})
if($ReadySignal){
  $script:readySent=$false
  $script:window.Add_ContentRendered({
    if(-not $script:readySent){
      try{[IO.File]::WriteAllText($ReadySignal,'ready');$script:readySent=$true}catch{}
    }
  })
}
$script:window.Add_Closing({param($sender,$e)
  if($null -ne $script:exportProcess){$e.Cancel=$true;Set-Status '视频正在导出，请等待完成后再关闭。' $true}
})
$script:window.Add_Closed({
  $script:timer.Stop();$script:exportTimer.Stop();$script:waveTimer.Stop()
  if($null -ne $script:waveProcess){try{if(-not $script:waveProcess.HasExited){$script:waveProcess.Kill()};$script:waveProcess.Dispose()}catch{}}
  foreach($p in @($script:waveJob,$script:wavePath,($script:waveJob+'.error.txt'))){if($p -and [IO.File]::Exists($p)){try{[IO.File]::Delete($p)}catch{}}}
  $script:Media.Stop()
})
[void]$script:window.ShowDialog()
