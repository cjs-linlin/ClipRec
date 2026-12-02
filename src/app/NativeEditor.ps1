param(
  [Parameter(Mandatory=$true)][string]$VideoPath,
  [Parameter(Mandatory=$true)][string]$OutputDir,
  [Parameter(Mandatory=$true)][string]$ClipRecExe,
  [string]$ReadySignal = '',
  [string]$EditorConfigPath = '',
  [string]$StartupLog = '',
  [string]$LaunchTimeUtc = '',
  [string]$StopTimeUtc = '',
  [string]$PrefetchedZoomPath = ''
)
$ErrorActionPreference = 'Stop'
$script:startupWatch=[Diagnostics.Stopwatch]::StartNew()
function Write-StartupMetric([string]$phase) {
  if(-not $StartupLog){return}
  try {
    $now=[DateTimeOffset]::UtcNow
    $entry=@{phase=$phase;pid=$PID;utc=$now.ToString('o');scriptMs=[Math]::Round($script:startupWatch.Elapsed.TotalMilliseconds,3)}
    if($LaunchTimeUtc){$entry.launchMs=[Math]::Round(($now-[DateTimeOffset]::Parse($LaunchTimeUtc)).TotalMilliseconds,3)}
    if($StopTimeUtc){$entry.stopMs=[Math]::Round(($now-[DateTimeOffset]::Parse($StopTimeUtc)).TotalMilliseconds,3)}
    [IO.File]::AppendAllText($StartupLog,(($entry|ConvertTo-Json -Compress)+[Environment]::NewLine),[Text.UTF8Encoding]::new($false))
  } catch {} # Diagnostics can never block opening/editing a personal video.
}
Write-StartupMetric 'powershell-entry'
trap {
  $message = ($_ | Out-String)
  $errorLog = Join-Path $env:TEMP 'ClipRec-editor-error.log'
  try { [System.IO.File]::WriteAllText($errorLog,$message) } catch {}
  try { [System.Windows.MessageBox]::Show(('剪辑窗口遇到错误。详细日志：'+$errorLog),'ClipRec') | Out-Null } catch {}
  exit 1
}
Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Xaml
$interopPath=Join-Path $PSScriptRoot 'ClipRec.Interop.dll'
if([IO.File]::Exists($interopPath)){[void][Reflection.Assembly]::Load([IO.File]::ReadAllBytes($interopPath))}
Write-StartupMetric 'wpf-assemblies'
if(-not ('ClipRecPlaybackPresenter' -as [type])) {
  $references=@('System.dll','System.Core.dll',[Windows.FrameworkElement].Assembly.Location,[Windows.UIElement].Assembly.Location,[Windows.DependencyObject].Assembly.Location,[System.Xaml.XamlReader].Assembly.Location)
  Add-Type -Path @((Join-Path $PSScriptRoot 'EditorPlayback.cs'),(Join-Path $PSScriptRoot 'EditorZoom.cs')) -ReferencedAssemblies $references
}
Write-StartupMetric 'editor-types'
try {
  $interopPath=Join-Path $PSScriptRoot 'ClipRec.Interop.dll'
  if('ClipRecTaskbarIdentity' -as [type]){[void][ClipRecTaskbarIdentity]::SetCurrentProcessExplicitAppUserModelID('ClipRec.Editor.v02')}
} catch {}
. (Join-Path $PSScriptRoot 'JsonArray.ps1')
. (Join-Path $PSScriptRoot 'ClipModel.ps1')
. (Join-Path $PSScriptRoot 'CropModel.ps1')
. (Join-Path $PSScriptRoot 'EditorSettings.ps1')
. (Join-Path $PSScriptRoot 'EditorBehavior.ps1')
. (Join-Path $PSScriptRoot 'EditorZoom.ps1')

if (-not [System.IO.File]::Exists($VideoPath)) {
  [System.Windows.MessageBox]::Show('原视频不存在。','ClipRec') | Out-Null
  exit 1
}
$script:defaultOutputDir=$OutputDir
if($env:CLIPREC_G2_TEST_PROFILE){
  $EditorConfigPath=Join-Path $env:CLIPREC_G2_TEST_PROFILE 'editor-settings.json'
  $script:defaultOutputDir=Join-Path $env:CLIPREC_G2_TEST_PROFILE 'exports'
}
if(-not $EditorConfigPath){$EditorConfigPath=Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'ClipRec\editor-settings.json'}
$loadedSettings=Read-EditorSettings $EditorConfigPath $script:defaultOutputDir
$script:appliedSettings=$loadedSettings.settings
$script:initialWarning=$loadedSettings.warning
$OutputDir=$script:appliedSettings.outputDir
$layoutPath = Join-Path $PSScriptRoot 'EditorLayout.xaml'
$xaml = [System.IO.File]::ReadAllText($layoutPath, [System.Text.Encoding]::UTF8)

$reader = New-Object System.Xml.XmlNodeReader ([xml]$xaml)
$script:window = [System.Windows.Markup.XamlReader]::Load($reader)
$iconPath=Join-Path $PSScriptRoot 'ClipRec.ico'
if([IO.File]::Exists($iconPath)) {
  $decoder=[System.Windows.Media.Imaging.BitmapDecoder]::Create([Uri]::new($iconPath),[System.Windows.Media.Imaging.BitmapCreateOptions]::PreservePixelFormat,[System.Windows.Media.Imaging.BitmapCacheOption]::OnLoad)
  $script:window.Icon=$decoder.Frames | Sort-Object PixelWidth -Descending | Select-Object -First 1
}
$controlNames = @('RootGrid','TitleBar','MinimizeBtn','MaximizeBtn','CloseWindowBtn','PreviewCard','PreviewStage','TimelineRuler','PlayheadLayer','TimelineScrollbar','ClockTotal','RangeAllLabel','RangeSelectedLabel','RangeSelectedCheck','Header','PreviewPanel','PlaybackBar','TimelinePanel','Footer','BrandIcon','FileTitle','Media','NoVideo','CenterPlayBtn','StartBtn','PlayBtn','NextBtn','FullscreenBtn','Seek','SeekHost','SeekTrack','SeekThumb','Clock','Timeline','TimeLabel','SplitBtn','DeleteBtn','UndoBtn','RedoBtn','TrimStart','TrimEnd','CopyBtn','SaveBtn','FolderBtn','Status','OutputLabel','Speed','ExportRange','Resolution','FrameRate','ChooseFolderBtn','Volume','VideoInfo','ExportSummary','TimelineScroll','CropBtn','RangeAllBtn','RangeSelectedBtn','MergeBtn','VideoSurface','CropOverlay','CropOutline','CropMove','CropResize','CropTop','CropBottom','CropLeft','CropRight','CropTools','CropRatio','CropReset','CropDone','MuteBtn','SettingsBtn','SettingsOverlay','SettingsDialog','CloseSettingsBtn','CancelSettingsBtn','ApplySettingsBtn','OpenAfterSave','SettingsError')
foreach ($name in $controlNames) {
  Set-Variable -Name $name -Scope Script -Value $script:window.FindName($name)
}
$script:ZoomViewport=$script:window.FindName('ZoomViewport')
$script:ZoomCanvas=$script:window.FindName('ZoomCanvas')
$script:CopyActionLabel=$script:window.FindName('CopyActionLabel')
$script:SaveActionLabel=$script:window.FindName('SaveActionLabel')
$script:FileTitle.Text = [System.IO.Path]::GetFileName($VideoPath)
$script:FileTitle.ToolTip = $VideoPath
$logo=Join-Path $PSScriptRoot 'assets\editor-logo.png'
if([IO.File]::Exists($logo)){$script:BrandIcon.Source=[Windows.Media.Imaging.BitmapImage]::new([Uri]::new($logo))}else{$script:BrandIcon.Source=$script:window.Icon}
$script:OutputLabel.Text = $OutputDir
$workArea = [System.Windows.SystemParameters]::WorkArea
$script:window.Width = [Math]::Max(760, [Math]::Min(1360, $workArea.Width - 24))
$script:window.Height = [Math]::Max(600, [Math]::Min(860, $workArea.Height - 24))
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
$script:playheadTransform = $null
$script:positionRenderingActive = $false
$script:trimDrag = $null
$script:OutputDir = $OutputDir
$script:wave = @()
$script:waveProcess = $null
$script:waveJob = ''
$script:wavePath = ''
$script:crop = $null
$script:timelineZoom = 1.0
$script:settingsOpen=$false
$script:draftRange='all'
$script:fullScreen=$false
$script:muted=$false
$script:mediaReady=$false
$script:buffering=$false
$script:zoomInitialized=$false
$script:zoomWarning=''
$script:zoomTask=$null
$script:mediaOpened=$false
$script:mediaWarmupQueued=$false
$script:editorClosed=$false
$script:pendingPlay=$false
$script:positionPresenter=[ClipRecPlaybackPresenter]::new($script:Media,$script:Seek,$script:SeekHost,$script:SeekTrack,$script:SeekThumb.RenderTransform,$script:Clock,$script:ClockTotal)
$script:tracePath=$env:CLIPREC_EDITOR_TRACE_PATH
$script:traceWatch=[Diagnostics.Stopwatch]::StartNew()
$script:Speed.SelectedIndex=2
Write-StartupMetric 'window-initialized'

function Set-Status([string]$message,[bool]$isError=$false) {
  $script:Status.Text = $message
  if ($isError) { $script:Status.Foreground = [System.Windows.Media.Brushes]::Salmon }
  else { $script:Status.Foreground = Brush '#ADB3BE' }
}
function Update-PreviewState {
  $showPlay=$script:mediaReady -and -not $script:playing -and -not $script:fullScreen -and $script:CropOverlay.Visibility -ne 'Visible'
  $visibility=if($showPlay){'Visible'}else{'Collapsed'}
  if([string]$script:CenterPlayBtn.Visibility -ne $visibility){$script:CenterPlayBtn.Visibility=$visibility}
  $image=$script:window.Resources[$(if($script:playing){'PauseImage'}else{'PlayImage'})]
  if($script:PlayBtn.Content.Source -ne $image){$script:PlayBtn.Content.Source=$image}
  Update-PositionRendering
}
function Stop-PositionRendering {
  $script:positionPresenter.Stop()
  $script:positionRenderingActive=$false
}
function Update-PositionRendering {
  $needed=$script:playing -and $script:mediaReady -and -not $script:buffering -and $script:window.IsVisible -and $script:window.WindowState -ne 'Minimized' -and (-not $script:fullScreen -or $script:positionPresenter.HasZoom)
  if($needed){$script:positionPresenter.Start()}else{$script:positionPresenter.Stop()}
  $script:positionRenderingActive=$script:positionPresenter.IsRunning
}
function Write-PlaybackDiagnostics {
  if(-not $script:tracePath){return}
  try {
    $p=$script:positionPresenter;$seconds=$p.ActiveSeconds
    $data=@{phase='G3-stage1';pid=$PID;frameCallbacks=$p.FrameCount;activeSeconds=$seconds;averageFrameRate=$(if($seconds -gt 0){$p.FrameCount/$seconds}else{0});meanUpdateMs=$p.MeanUpdateMilliseconds;maxUpdateMs=$p.MaxUpdateMilliseconds;maxFrameGapMs=$p.MaxFrameGapMilliseconds;rawPositionChanges=$p.RawPositionChanges;maxRawStaleMs=$p.MaxRawStaleMilliseconds;textUpdates=$p.TextUpdates;userSeekRequests=$p.UserSeekRequests;rendererActive=$p.IsRunning;error=$p.LastError}
    [IO.File]::WriteAllText($script:tracePath,($data|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
  } catch {}
}
function Open-EditorSettings {
  if($script:fullScreen){return}
  $script:draftSettings=Copy-EditorSettings $script:appliedSettings
  $script:draftRange=[string]$script:ExportRange.SelectedItem.Tag
  $script:OutputLabel.Text=$script:draftSettings.outputDir
  foreach($pair in @(@($script:Resolution,'height'),@($script:FrameRate,'fps'))){foreach($item in $pair[0].Items){if([int]$item.Tag -eq [int]$script:draftSettings[$pair[1]]){$pair[0].SelectedItem=$item;break}}}
  $script:OpenAfterSave.IsChecked=$script:draftSettings.openAfterSave
  $script:SettingsError.Text=''
  $script:settingsOpen=$true
  foreach($panel in @($script:Header,$script:PreviewPanel,$script:TimelinePanel,$script:Footer)){$panel.IsEnabled=$false}
  $script:SettingsOverlay.Visibility='Visible'
  Update-RangeButtons
  [void]$script:OutputLabel.Focus()
}
function Close-EditorSettings {
  $script:SettingsOverlay.Visibility='Collapsed';$script:settingsOpen=$false
  foreach($panel in @($script:Header,$script:PreviewPanel,$script:TimelinePanel,$script:Footer)){$panel.IsEnabled=$true}
  $script:draftSettings=$null
  [void]$script:SettingsBtn.Focus()
}
function Apply-EditorSettings {
  try {
    $candidate=@{outputDir=$script:OutputLabel.Text.Trim();height=[int]$script:Resolution.SelectedItem.Tag;fps=[int]$script:FrameRate.SelectedItem.Tag;openAfterSave=[bool]$script:OpenAfterSave.IsChecked}
    $saved=Submit-EditorSettings $EditorConfigPath $candidate
    $script:appliedSettings=$saved;$script:OutputDir=$saved.outputDir
    $script:ExportRange.SelectedIndex=if($script:draftRange -eq 'selected'){1}else{0}
    Close-EditorSettings
    if($script:clips.Count -gt 0){Sync-UI}
    Set-Status '导出设置已保存。'
  } catch {$script:SettingsError.Text=$_.Exception.Message}
}
function Update-RangeButtons {
  $all=$script:draftRange -eq 'all'
  $script:RangeAllBtn.Background=Brush $(if($all){'#3C424C'}else{'#00000000'})
  $script:RangeSelectedBtn.Background=Brush $(if($all){'#00000000'}else{'#3C424C'})
  $script:RangeAllBtn.Content.Children[0].Visibility=if($all){'Visible'}else{'Collapsed'}
  $script:RangeSelectedCheck.Visibility=if($all){'Collapsed'}else{'Visible'}
  $script:RangeAllLabel.Margin=[Windows.Thickness]::new($(if($all){5}else{0}),0,0,0)
  $script:RangeSelectedLabel.Margin=[Windows.Thickness]::new($(if($all){0}else{5}),0,0,0)
  $script:RangeAllLabel.Foreground=Brush $(if($all){'#F0F3F8'}else{'#B6BFCC'})
  $script:RangeSelectedLabel.Foreground=Brush $(if($all){'#B6BFCC'}else{'#F0F3F8'})
}
function Move-AdjacentClip([int]$direction) {
  $target=Get-AdjacentClipTarget $script:clips $script:Media.Position.TotalSeconds $direction
  if($null -eq $target){return}
  $wasPlaying=$script:playing
  Seek-Source $target.source
  if($wasPlaying){$script:Media.Play()}else{$script:Media.Pause()}
}
function Enter-EditorFullscreen {
  if($script:fullScreen -or $script:settingsOpen){return}
  $script:windowSnapshot=Get-EditorWindowSnapshot $script:window
  $script:cropOverlayBeforeFullscreen=$script:CropOverlay.Visibility;$script:cropToolsBeforeFullscreen=$script:CropTools.Visibility
  $script:CropOverlay.Visibility='Collapsed';$script:CropTools.Visibility='Collapsed';Refresh-CropPreview
  $script:previewMargin=$script:PreviewPanel.Margin
  $script:fullScreen=$true
  $script:window.WindowState='Normal';$script:window.WindowStyle='None';$script:window.ResizeMode='NoResize';$script:window.WindowState='Maximized'
  foreach($panel in @($script:TitleBar,$script:Header,$script:TimelinePanel,$script:Footer,$script:PlaybackBar,$script:Seek,$script:CenterPlayBtn)){$panel.Visibility='Collapsed'}
  $script:PreviewCard.Margin=[Windows.Thickness]::new(0)
  [Windows.Controls.Grid]::SetRow($script:PreviewCard,0);[Windows.Controls.Grid]::SetRowSpan($script:PreviewCard,5)
  foreach($i in @(0,1,3,4)){$script:RootGrid.RowDefinitions[$i].Height=[Windows.GridLength]::new(0)}
  $script:VideoSurface.Width=[double]::NaN;$script:VideoSurface.Height=[double]::NaN;$script:VideoSurface.HorizontalAlignment='Stretch';$script:VideoSurface.VerticalAlignment='Stretch'
  $script:PreviewPanel.RowDefinitions[1].Height=[Windows.GridLength]::new(0);$script:PreviewPanel.RowDefinitions[2].Height=[Windows.GridLength]::new(0)
  Update-PreviewState
}
function Exit-EditorFullscreen {
  if(-not $script:fullScreen){return}
  $script:fullScreen=$false
  foreach($panel in @($script:TitleBar,$script:Header,$script:TimelinePanel,$script:Footer,$script:PlaybackBar,$script:Seek)){$panel.Visibility='Visible'}
  [Windows.Controls.Grid]::SetRow($script:PreviewCard,2);[Windows.Controls.Grid]::SetRowSpan($script:PreviewCard,1)
  $script:PreviewCard.Margin=[Windows.Thickness]::new(20,8,20,16)
  $script:RootGrid.RowDefinitions[0].Height=[Windows.GridLength]::new(28);$script:RootGrid.RowDefinitions[1].Height=[Windows.GridLength]::new(64);$script:RootGrid.RowDefinitions[3].Height=[Windows.GridLength]::new(228);$script:RootGrid.RowDefinitions[4].Height=[Windows.GridLength]::new(28)
  $script:PreviewPanel.RowDefinitions[1].Height=[Windows.GridLength]::new(14);$script:PreviewPanel.RowDefinitions[2].Height=[Windows.GridLength]::new(62)
  $script:VideoSurface.Width=700;$script:VideoSurface.Height=396;$script:VideoSurface.HorizontalAlignment='Center';$script:VideoSurface.VerticalAlignment='Center'
  Restore-EditorWindow $script:window $script:windowSnapshot
  $script:CropOverlay.Visibility=$script:cropOverlayBeforeFullscreen;$script:CropTools.Visibility=$script:cropToolsBeforeFullscreen
  Refresh-CropPreview
  if($script:CropOverlay.Visibility -eq 'Visible'){Refresh-CropOverlay}
  Update-PreviewState
  [void]$script:FullscreenBtn.Focus()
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
  if(-not $script:mediaReady){return}
  $target=[Math]::Max(0.0,[Math]::Min([double]$script:duration,$seconds))
  try {$script:positionPresenter.NotifySeek($target);$script:Media.Position=[TimeSpan]::FromSeconds($target)}
  catch {$script:positionPresenter.CancelPendingSeek();Refresh-Position;Set-Status '定位视频失败。' $true}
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
function Get-EditorTimelineX([double]$time) {
  if(-not $script:timelineLayout){return 0.0}
  foreach($item in $script:timelineLayout){if($time -lt $item.start+$item.duration){return $item.left+[Math]::Max(0.0,$time-$item.start)/$item.duration*$item.width}}
  $last=$script:timelineLayout[-1];return $last.left+$last.width
}
function Get-EditorTimelineTime([double]$x) {
  if(-not $script:timelineLayout){return 0.0}
  foreach($item in $script:timelineLayout){
    if($x -lt $item.left){return $item.start}
    if($x -lt $item.left+$item.width){return $item.start+[Math]::Max(0.0,$x-$item.left)/$item.width*$item.duration}
  }
  $last=$script:timelineLayout[-1];return $last.start+$last.duration
}
function Render-Timeline {
  $script:Timeline.Children.Clear();$script:TimelineRuler.Children.Clear();$script:PlayheadLayer.Children.Clear()
  $script:playhead=$null
  $script:playheadTransform=$null
  $script:timelineLayout=$null
  $total=Total-Duration
  $starts=[Collections.Generic.List[double]]::new();$ends=[Collections.Generic.List[double]]::new();$offsets=[Collections.Generic.List[double]]::new();$elapsed=0.0
  foreach($clip in $script:clips){foreach($part in (Get-ClipParts $clip)){$starts.Add([double]$part.Start);$ends.Add([double]$part.End);$offsets.Add($elapsed);$elapsed += [double]$part.End-[double]$part.Start}}
  $script:positionPresenter.SetSegments($starts.ToArray(),$ends.ToArray(),$offsets.ToArray(),$total)
  $script:positionPresenter.SetLayout([double[]]@(),[double[]]@(),[double[]]@(),[double[]]@(),$null,$null)
  $width=[double]$script:Timeline.ActualWidth
  if($total -le 0 -or $width -lt 80){return}
  $gap=[Math]::Min(4,$width/[Math]::Max(1,4*$script:clips.Count))
  $usable=[Math]::Max(1,$width-$gap*($script:clips.Count-1));$left=0.0;$editStart=0.0
  $script:timelineLayout=@(foreach($clip in $script:clips){$duration=Get-ClipDuration $clip;$bodyWidth=$duration/$total*$usable;@{left=$left;width=$bodyWidth;start=$editStart;duration=$duration};$left+=$bodyWidth+$gap;$editStart+=$duration})
  $rulerWidth=[double]$script:TimelineRuler.ActualWidth
  $line=New-Object Windows.Shapes.Rectangle;$line.Width=$rulerWidth;$line.Height=1;$line.Fill=Brush '#30343B'
  [Windows.Controls.Canvas]::SetTop($line,35);[void]$script:TimelineRuler.Children.Add($line)
  $divider=New-Object Windows.Shapes.Rectangle;$divider.Width=1;$divider.Height=36;$divider.Fill=Brush '#343A43'
  [Windows.Controls.Canvas]::SetLeft($divider,48);[void]$script:TimelineRuler.Children.Add($divider)
  $major=[Math]::Max(3600,[Math]::Ceiling(($total/[Math]::Max(1,($width/60)))/3600)*3600)
  foreach($interval in @(1,2,5,10,15,30,60,120,300,600,1800,3600)){if($interval -ge $total/[Math]::Max(1,($width/60))){$major=[double]$interval;break}}
  $minor=$major/5
  for($tick=0;$tick -le [Math]::Floor($total/$minor);$tick++){
    $time=$tick*$minor;$x=56+(Get-EditorTimelineX $time);$isMajor=($tick%5 -eq 0)
    $mark=New-Object Windows.Shapes.Rectangle;$mark.Width=1;$mark.Height=if($isMajor){13}else{7};$mark.Fill=Brush $(if($isMajor){'#707A8B'}else{'#424A57'})
    [Windows.Controls.Canvas]::SetLeft($mark,$x);[Windows.Controls.Canvas]::SetTop($mark,$(if($isMajor){23}else{29}));[void]$script:TimelineRuler.Children.Add($mark)
    if($isMajor){
      $label=New-Object Windows.Controls.TextBlock;$label.Text=Format-Time $time;$label.FontFamily=[Windows.Media.FontFamily]::new('JetBrains Mono, Consolas');$label.FontSize=11;$label.Height=15;$label.Foreground=Brush '#959EAC'
      [Windows.Controls.Canvas]::SetLeft($label,[Math]::Min($rulerWidth-49,$x));[Windows.Controls.Canvas]::SetTop($label,6);[void]$script:TimelineRuler.Children.Add($label)
    }
  }
  $maxWave=0.001;foreach($v in $script:wave){$maxWave=[Math]::Max($maxWave,[double]$v)}
  $offset=0.0;$editedOffset=0.0;$selectedLeft=0.0;$selectedWidth=0.0
  for($i=0;$i -lt $script:clips.Count;$i++){
    $c=$script:clips[$i];$len=Get-ClipDuration $c;$layout=$script:timelineLayout[$i];$w=$layout.width;$offset=$layout.left;$editedOffset=$layout.start
    if($i -eq $script:selected){$selectedLeft=$offset;$selectedWidth=$w}
    $selected=$script:multiSelected.Contains($i)
    $b=New-Object Windows.Controls.Border;$b.Width=$w;$b.Height=92;$b.Background=Brush $(if($selected){'#6C2E35'}else{'#57292E'});$b.CornerRadius=[Windows.CornerRadius]::new(5);$b.Tag=$i
    $b.ToolTip=('片段 {0}  {1}—{2}' -f ($i+1),(Format-Time $c.Start),(Format-Time $c.End))
    $content=New-Object Windows.Controls.Canvas;$content.Width=$w;$content.Height=92
    if($script:wave.Count -gt 0 -and $script:duration -gt 0){
      $count=[Math]::Max(1,[int](($w-16)/3.5))
      $waveParts=@(Get-ClipParts $c);$partIndex=0;$partOffset=0.0
      $geometry=[Windows.Media.StreamGeometry]::new();$context=$geometry.Open()
      try {
        for($j=0;$j -lt $count;$j++){
          $localTime=$len*($j+0.5)/$count
          while($partIndex -lt $waveParts.Count-1 -and $localTime -ge $partOffset+[double]$waveParts[$partIndex].End-[double]$waveParts[$partIndex].Start){
            $partOffset += [double]$waveParts[$partIndex].End-[double]$waveParts[$partIndex].Start;$partIndex++
          }
          $source=[double]$waveParts[$partIndex].Start+$localTime-$partOffset
          $index=[Math]::Min($script:wave.Count-1,[Math]::Max(0,[int][Math]::Floor($source/$script:duration*$script:wave.Count)))
          $h=[Math]::Max(2,22*[double]$script:wave[$index]/$maxWave);$x=8+$j*3.5
          $context.BeginFigure([Windows.Point]::new($x,87-$h),$true,$true)
          $context.LineTo([Windows.Point]::new($x+1,87-$h),$true,$false)
          $context.LineTo([Windows.Point]::new($x+1,87),$true,$false)
          $context.LineTo([Windows.Point]::new($x,87),$true,$false)
        }
      } finally {$context.Close()}
      $geometry.Freeze()
      $wave=New-Object Windows.Shapes.Path;$wave.Data=$geometry;$wave.Fill=Brush '#D8A6AB';$wave.Opacity=0.62;$wave.IsHitTestVisible=$false
      [void]$content.Children.Add($wave)
    }
    $outline=New-Object Windows.Shapes.Rectangle;$outline.Width=$w;$outline.Height=92;$outline.RadiusX=5;$outline.RadiusY=5;$outline.Stroke=Brush $(if($selected){'#E1A0A5'}else{'#98636A'});$outline.StrokeThickness=if($selected){1.5}else{1};$outline.IsHitTestVisible=$false;[void]$content.Children.Add($outline)
    $b.Child=$content
    [Windows.Controls.Canvas]::SetLeft($b,$offset);[Windows.Controls.Canvas]::SetTop($b,16);[void]$script:Timeline.Children.Add($b)
    $offset+=$w+4;$editedOffset+=$len
  }
  foreach($edge in $(if($script:multiSelected.Count -eq 1){@('start','end')}else{@()})){
    $thumb=New-Object Windows.Controls.Primitives.Thumb;$thumb.Width=6;$thumb.Height=26;$thumb.Cursor=[Windows.Input.Cursors]::SizeWE;$thumb.Tag=$edge
    $thumb.Template=[Windows.Markup.XamlReader]::Parse('<ControlTemplate xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" TargetType="Thumb"><Border Background="#F2D5D8" CornerRadius="3"/></ControlTemplate>')
    $thumb.ToolTip=if($edge -eq 'start'){'拖动裁剪片段开头'}else{'拖动裁剪片段结尾'}
    [Windows.Controls.Canvas]::SetLeft($thumb,$(if($edge -eq 'start'){$selectedLeft-3}else{$selectedLeft+$selectedWidth-3}));[Windows.Controls.Canvas]::SetTop($thumb,49)
$thumb.Add_DragStarted({param($sender,$e)
      $clip=$script:clips[$script:selected]
      $script:Media.Pause();$script:playing=$false;Update-PreviewState
      $script:trimDrag=@{edge=[string]$sender.Tag;index=$script:selected;start=0.0;end=(Get-ClipDuration $clip);delta=0.0;scale=(Total-Duration)/[Math]::Max(1.0,$script:Timeline.ActualWidth)}
      if($script:timelineLayout){$item=$script:timelineLayout[$script:selected];$script:trimDrag.scale=$item.duration/[Math]::Max(1.0,$item.width)}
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
  $head=New-Object Windows.Controls.Canvas;$head.Width=1.5;$head.Height=160;$head.IsHitTestVisible=$false
  $head.UseLayoutRounding=$false;$head.SnapsToDevicePixels=$false
  $head.RenderTransform=[Windows.Media.TranslateTransform]::new()
  [Windows.Controls.Canvas]::SetLeft($head,56)
  $redLine=New-Object Windows.Shapes.Rectangle;$redLine.Width=1.5;$redLine.Height=160;$redLine.Fill=Brush '#EC777E';[void]$head.Children.Add($redLine)
  $capsule=New-Object Windows.Controls.Border;$capsule.Width=56;$capsule.Height=24;$capsule.Background=Brush '#A7444B';$capsule.CornerRadius=[Windows.CornerRadius]::new(4)
  $timeText=New-Object Windows.Controls.TextBlock;$timeText.FontFamily=[Windows.Media.FontFamily]::new('JetBrains Mono, Consolas');$timeText.FontSize=11;$timeText.Foreground=Brush '#FFFFFF';$timeText.HorizontalAlignment='Center';$timeText.VerticalAlignment='Center'
  $capsule.Child=$timeText;[Windows.Controls.Canvas]::SetLeft($capsule,-27);[void]$head.Children.Add($capsule)
  $pointer=New-Object Windows.Shapes.Path;$pointer.Data=[Windows.Media.Geometry]::Parse('M0 0l12 0-6 8z');$pointer.Fill=Brush '#EC777E'
  [Windows.Controls.Canvas]::SetLeft($pointer,-5);[Windows.Controls.Canvas]::SetTop($pointer,23);[void]$head.Children.Add($pointer)
  [void]$script:PlayheadLayer.Children.Add($head);$script:playhead=$head;$script:playheadTransform=$head.RenderTransform;$script:playheadLabel=$timeText
  $script:positionPresenter.SetLayout([double[]]@($script:timelineLayout|ForEach-Object{$_.start}),[double[]]@($script:timelineLayout|ForEach-Object{$_.duration}),[double[]]@($script:timelineLayout|ForEach-Object{$_.left}),[double[]]@($script:timelineLayout|ForEach-Object{$_.width}),$script:playheadTransform,$timeText)
  $script:TimelineScrollbar.Width=[Math]::Max(0,$width*(854.0/1244.0))
  Refresh-Position
  Update-PreviewState
}
function Refresh-Position([double]$SourceSeconds=[double]::NaN) {
  if ($script:duration -le 0 -or $script:clips.Count -eq 0) {return}
  $src=if([double]::IsNaN($SourceSeconds)){[double]$script:Media.Position.TotalSeconds}else{$SourceSeconds}
  $script:positionPresenter.UpdateSource($src)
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
  if(-not $script:mediaReady -or -not $script:zoomInitialized){$script:pendingPlay=-not $script:pendingPlay;Set-Status $(if($script:pendingPlay){'正在准备首帧，准备好后开始播放。'}else{'正在准备首帧。'});return}
  if ($script:duration -le 0) {return}
  if($script:playing){$script:Media.Pause();$script:playing=$false;Update-PreviewState;return}
  $t=[double]$script:Media.Position.TotalSeconds
  $inside=$false
  foreach($c in $script:clips){foreach($p in (Get-ClipParts $c)){if($t -ge [double]$p.Start -and $t -lt ([double]$p.End-0.04)){$inside=$true;break}};if($inside){break}}
  if(-not $inside){Seek-Source ([double]$script:clips[0].Start)}
  $script:Media.Play();$script:playing=$true;Update-PreviewState
}
function Begin-Export([bool]$copy) {
  if($script:duration -le 0){Set-Status '视频还未加载完成。' $true;return}
  if($script:exportProcess -ne $null -and -not $script:exportProcess.HasExited){Set-Status '正在生成 MP4，请勿重复点击。';return}
  $directory=Resolve-EditorDirectory $script:appliedSettings.outputDir $script:defaultOutputDir
  if(-not $directory.path){Set-Status $directory.warning $true;return}
  if($directory.warning){Set-Status $directory.warning $true}
  $script:appliedSettings.outputDir=$directory.path;$script:OutputDir=$directory.path
  $script:exportSettings=Copy-EditorSettings $script:appliedSettings
  $script:SaveBtn.IsEnabled=$false
  $script:CopyBtn.IsEnabled=$false
  $script:exportCopy=$copy
  $script:exportResetTimer.Stop()
  Set-ExportButtonState 'busy'
  $stamp=[DateTime]::Now.ToString('yyyyMMdd-HHmmss-fff')
  $script:exportPath=[System.IO.Path]::Combine($script:exportSettings.outputDir,('ClipRec-'+$stamp+'.mp4'))
  $script:exportJob=[System.IO.Path]::Combine([System.IO.Path]::GetTempPath(),('ClipRec-'+[Guid]::NewGuid().ToString('N')+'.json'))
  $segs=if([string]$script:ExportRange.SelectedItem.Tag -eq 'selected'){@(foreach($idx in ($script:multiSelected | Sort-Object)){foreach($p in (Get-ClipParts $script:clips[$idx])){@{start=[double]$p.Start;end=[double]$p.End}}})}else{@(foreach($c in $script:clips){foreach($p in (Get-ClipParts $c)){@{start=[double]$p.Start;end=[double]$p.End}}})}
  $segs=@($segs)
  $rate=[double]::Parse([string]$script:Speed.SelectedItem.Tag,[System.Globalization.CultureInfo]::InvariantCulture)
  $data=@{source=$VideoPath;output=$script:exportPath;segments=$segs;speed=$rate;height=$script:exportSettings.height;fps=$script:exportSettings.fps;crop=$script:crop;mute=$script:muted}|ConvertTo-Json -Depth 5 -Compress
  $utf8=New-Object System.Text.UTF8Encoding($false)
  try {
  [System.IO.File]::WriteAllText($script:exportJob,$data,$utf8)
  $info=New-Object System.Diagnostics.ProcessStartInfo
  $info.FileName=$ClipRecExe
  $info.Arguments='--render "'+$script:exportJob+'"'
  $info.UseShellExecute=$false
  $info.CreateNoWindow=$true
    $script:exportProcess=New-Object System.Diagnostics.Process
    $script:exportProcess.StartInfo=$info
    if(-not $script:exportProcess.Start()){throw '导出子进程无法启动'}
    Set-Status (($directory.warning+' 正在生成 MP4… 根据片段长度可能需要一些时间。').Trim())
    $script:exportTimer.Start()
  } catch {
    $script:SaveBtn.IsEnabled=$true;$script:CopyBtn.IsEnabled=$true
    Set-ExportButtonState 'idle'
    if($null -ne $script:exportProcess){try{$script:exportProcess.Dispose()}catch{};$script:exportProcess=$null}
    if($script:exportJob -and [IO.File]::Exists($script:exportJob)){try{[IO.File]::Delete($script:exportJob)}catch{}}
    Set-Status ('导出启动失败：'+$_.Exception.Message) $true
  }
}

function Set-ExportButtonState([string]$state) {
  $script:CopyActionLabel.Text='复制视频';$script:SaveActionLabel.Text='保存视频'
  $label=if($script:exportCopy){$script:CopyActionLabel}else{$script:SaveActionLabel}
  if($state -eq 'busy'){$label.Text=if($script:exportCopy){'复制中...'}else{'保存中...'}}
  if($state -eq 'success'){$label.Text=if($script:exportCopy){'✓ 已复制'}else{'✓ 已保存'};$script:exportResetTimer.Start()}
}
$script:exportResetTimer=[Windows.Threading.DispatcherTimer]::new()
$script:exportResetTimer.Interval=[TimeSpan]::FromMilliseconds(1500)
$script:exportResetTimer.Add_Tick({$script:exportResetTimer.Stop();if($null -eq $script:exportProcess){Set-ExportButtonState 'idle'}})

$script:timer=New-Object System.Windows.Threading.DispatcherTimer
$script:timer.Interval=[TimeSpan]::FromMilliseconds(120)
$script:timer.Add_Tick({
  if($script:duration -le 0){return}
  if($script:playing -and -not $script:buffering) {
    $t=[double]$script:Media.Position.TotalSeconds
    $target=0.0;$action=$script:positionPresenter.GetPlaybackBoundary($t,[ref]$target)
    if($action -eq 1){Seek-Source $target}elseif($action -eq 2){$script:Media.Pause();$script:playing=$false;Update-PreviewState}
  }
  if(-not $script:positionRenderingActive){Refresh-Position}
  Update-PreviewState
  if($script:tracePath -and $script:traceWatch.Elapsed.TotalSeconds -ge 2){Write-PlaybackDiagnostics;$script:traceWatch.Restart()}
})
$script:exportTimer=New-Object System.Windows.Threading.DispatcherTimer
$script:exportTimer.Interval=[TimeSpan]::FromMilliseconds(220)
$script:exportTimer.Add_Tick({
  if($script:exportProcess -eq $null){return}
  if(-not $script:exportProcess.HasExited){return}
  $script:exportTimer.Stop()
  $script:SaveBtn.IsEnabled=$true;$script:CopyBtn.IsEnabled=$true
  $code=$script:exportProcess.ExitCode
  $completed=$false
  if($code -eq 0 -and [System.IO.File]::Exists($script:exportPath)) {
    $action=Get-ExportCompletionAction $true $script:exportCopy $script:exportSettings.openAfterSave
    if ($action -eq 'copy') {
      try {
        $collection=New-Object System.Collections.Specialized.StringCollection
        [void]$collection.Add($script:exportPath)
        [System.Windows.Clipboard]::SetFileDropList($collection)
        $completed=$true
        Set-Status ('✓ 已复制视频文件，可到聊天软件 Ctrl+V 粘贴。视频保留在 '+$script:exportSettings.outputDir)
      }catch{Set-Status ('已保存 MP4，但复制失败：'+$_.Exception.Message) $true}
    } else {
      $completed=$true
      Set-Status ('✓ 已保存 MP4：'+$script:exportPath)
      if($action -eq 'openDirectory'){try{Start-Process -FilePath explorer.exe -ArgumentList ('"'+$script:exportSettings.outputDir+'"')}catch{Set-Status ('视频已保存，但无法打开目录：'+$_.Exception.Message) $true}}
    }
    $zoomExportWarning=Read-EditorExportWarning $script:exportJob
    if($zoomExportWarning){Set-Status ($script:Status.Text+'；'+$zoomExportWarning) $true}
  } else {
    $details='';$errorFile=$script:exportJob+'.error.txt'
    if([System.IO.File]::Exists($errorFile)){$details=[System.IO.File]::ReadAllText($errorFile)}
    Set-Status ('导出失败：'+$details) $true
  }
  foreach($path in @($script:exportJob,($script:exportJob+'.error.txt'),($script:exportJob+'.warning.txt'))){try{[System.IO.File]::Delete($path)}catch{}}
  $script:exportProcess.Dispose();$script:exportProcess=$null
  Set-ExportButtonState $(if($completed){'success'}else{'idle'})
})
$script:waveTimer=New-Object System.Windows.Threading.DispatcherTimer
$script:waveTimer.Interval=[TimeSpan]::FromMilliseconds(300)
$script:waveTimer.Add_Tick({
  if($null -eq $script:waveProcess -or -not $script:waveProcess.HasExited){return}
  $script:waveTimer.Stop()
  Write-StartupMetric 'waveform-ready'
  if($script:waveProcess.ExitCode -eq 0 -and [IO.File]::Exists($script:wavePath)){
    try {$script:wave=@(Read-JsonArray ([IO.File]::ReadAllText($script:wavePath))); if($script:wave.Count -gt 0){Render-Timeline}}catch{$script:wave=@();Set-Status '波形加载失败，仍可继续剪辑。' $true}
  } else {Set-Status '波形提取失败，仍可继续剪辑。' $true}
  $script:waveProcess.Dispose();$script:waveProcess=$null
  foreach($p in @($script:waveJob,$script:wavePath,($script:waveJob+'.error.txt'))){if($p -and [IO.File]::Exists($p)){try{[IO.File]::Delete($p)}catch{}}}
})

function Start-EditorWave {
  if($script:editorClosed -or $script:waveStarted){return}
  $script:waveStarted=$true
  try {
    $script:waveJob=[IO.Path]::Combine([IO.Path]::GetTempPath(),('ClipRec-wave-'+[Guid]::NewGuid().ToString('N')+'.json'))
    $script:wavePath=$script:waveJob+'.result.json'
    [IO.File]::WriteAllText($script:waveJob,(@{source=$VideoPath;output=$script:wavePath}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false))
    $info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=$ClipRecExe;$info.Arguments='--wave "'+$script:waveJob+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
    $script:waveProcess=[Diagnostics.Process]::Start($info)
    $script:waveTimer.Start();Write-StartupMetric 'waveform-start'
  } catch {Set-Status '波形提取无法启动，仍可继续剪辑。' $true}
}

function Complete-EditorMediaWarmup {
  $script:mediaWarmupQueued=$false
  if($script:editorClosed -or -not $script:mediaOpened -or $script:buffering -or $script:mediaReady){return}
  # Source->Pause prerolls the decoder. This runs after the opened handler and
  # a dispatcher render opportunity, never Play/seek against an unopened media.
  $script:Media.Pause()
  $script:mediaReady=$true;$script:NoVideo.Visibility='Collapsed'
  Update-PreviewState;$script:timer.Start();Write-StartupMetric 'preview-ready'
  if($script:initialWarning){Set-Status $script:initialWarning $true}else{Set-Status '就绪。单击时间轴定位；S 分割，Delete 删除片段，Ctrl+Z 撤销。'}
  [void]$script:window.Dispatcher.BeginInvoke([Windows.Threading.DispatcherPriority]::ApplicationIdle,[Action]{Start-EditorWave})
  if($script:pendingPlay -and $script:zoomInitialized){$script:pendingPlay=$false;Toggle-Play}
}
function Queue-EditorMediaWarmup {
  if($script:mediaWarmupQueued -or $script:mediaReady -or -not $script:mediaOpened){return}
  $script:mediaWarmupQueued=$true
  [void]$script:window.Dispatcher.BeginInvoke([Windows.Threading.DispatcherPriority]::ContextIdle,[Action]{Complete-EditorMediaWarmup})
}
$script:backgroundTimer=[Windows.Threading.DispatcherTimer]::new()
$script:backgroundTimer.Interval=[TimeSpan]::FromMilliseconds(50)
$script:backgroundTimer.Add_Tick({
  if($null -eq $script:zoomTask -or -not (Receive-EditorZoomRead $script:zoomTask)){return}
  $script:backgroundTimer.Stop()
  $script:zoomWarning=[string]$script:zoomTask.warning
  $script:positionPresenter.SetZoom($script:zoomTask.model,$script:ZoomCanvas)
  $script:zoomInitialized=$true
  Refresh-CropPreview;Refresh-Position;Update-PositionRendering
  Write-StartupMetric 'zoom-ready'
  if($script:zoomWarning){Set-Status $script:zoomWarning $true}
  if($script:pendingPlay -and $script:mediaReady){$script:pendingPlay=$false;Toggle-Play}
})

$script:Media.Add_MediaOpened({
  if($script:mediaOpened){return}
  Write-StartupMetric 'media-opened'
  $script:Media.Pause()
  $script:playing=$false
  if(-not $script:Media.NaturalDuration.HasTimeSpan) {Set-Status '无法读取视频时长。' $true;return}
  $script:duration=[double]$script:Media.NaturalDuration.TimeSpan.TotalSeconds
  if($script:duration -le 0) {Set-Status '视频长度无效。' $true;return}
  $script:mediaOpened=$true
  $script:Media.Position=[TimeSpan]::Zero
  Refresh-CropPreview
  $size=[Math]::Round((Get-Item -LiteralPath $VideoPath).Length/1MB,1)
  $script:VideoInfo.Text=('文件：{0}`n分辨率：{1} × {2}`n原始时长：{3}`n大小：{4} MB' -f [IO.Path]::GetFileName($VideoPath),$script:Media.NaturalVideoWidth,$script:Media.NaturalVideoHeight,(Format-Time $script:duration),$size).Replace('`n',"`n")
  $script:clips.Clear()
  $script:clips.Add([pscustomobject]@{Start=0.0;End=$script:duration})
  $script:selected=0;$script:multiSelected.Clear();[void]$script:multiSelected.Add(0)
  Sync-UI
  Queue-EditorMediaWarmup
})
$script:Media.Add_MediaFailed({param($sender,$e) $script:mediaOpened=$false;$script:mediaReady=$false;$script:pendingPlay=$false;$script:NoVideo.Text='无法加载视频';$script:NoVideo.Visibility='Visible';Write-StartupMetric 'media-failed';Update-PreviewState;Set-Status ('无法播放视频：'+$e.ErrorException.Message) $true})
$script:MinimizeBtn.Add_Click({$script:window.WindowState='Minimized'})
$script:MaximizeBtn.Add_Click({$script:window.WindowState=if($script:window.WindowState -eq 'Maximized'){'Normal'}else{'Maximized'}})
$script:CloseWindowBtn.Add_Click({$script:window.Close()})
$script:window.Add_StateChanged({Update-PositionRendering})
$script:PlayBtn.Add_Click({Toggle-Play})
$script:CenterPlayBtn.Add_Click({Toggle-Play})
$script:StartBtn.Add_Click({Move-AdjacentClip -1})
$script:NextBtn.Add_Click({Move-AdjacentClip 1})
$script:FullscreenBtn.Add_Click({Enter-EditorFullscreen})
$script:positionPresenter.Add_UserSeekRequested({param($sender,$e) if(-not $script:updatingSeek -and $script:duration -gt 0 -and $script:clips.Count -gt 0){Seek-Source (Edit-To-Source ([double]$e.Seconds))}})
$script:Media.Add_BufferingStarted({$script:buffering=$true;Update-PositionRendering})
$script:Media.Add_BufferingEnded({$script:buffering=$false;Queue-EditorMediaWarmup;Update-PositionRendering})
$script:Timeline.Add_SizeChanged({if($script:clips.Count -gt 0){Render-Timeline}})
function Update-TimelineZoom {
  $script:Timeline.InvalidateMeasure()
}
$script:TimelineScroll.Add_SizeChanged({Update-TimelineZoom})
$script:TimelineScroll.Add_ScrollChanged({param($sender,$e) if($e.ViewportWidthChange -ne 0){Update-TimelineZoom}})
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
  if($null -eq $script:crop -or $script:CropOverlay.Visibility -eq 'Visible'){
    $script:ZoomViewport.Clip=$null;$script:ZoomViewport.RenderTransform=[Windows.Media.Transform]::Identity
    $script:positionPresenter.UpdateZoom($script:Media.Position.TotalSeconds)
    return
  }
  $r=Get-VideoDisplayRect $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  if($null -eq $r){return}
  $t=Get-CropPreviewTransform $script:crop $r $script:VideoSurface.ActualWidth $script:VideoSurface.ActualHeight
  $script:ZoomViewport.Clip=New-Object Windows.Media.RectangleGeometry ([Windows.Rect]::new($t.ClipX,$t.ClipY,$t.ClipW,$t.ClipH))
  $matrix=[Windows.Media.Matrix]::new($t.Scale,0,0,$t.Scale,$t.X,$t.Y)
  $script:ZoomViewport.RenderTransform=New-Object Windows.Media.MatrixTransform $matrix
  $script:positionPresenter.UpdateZoom($script:Media.Position.TotalSeconds)
}
function Reset-Crop {
  if($script:Media.NaturalVideoWidth -le 0 -or $script:Media.NaturalVideoHeight -le 0){return}
  $ratio=[double]::Parse([string]$script:CropRatio.SelectedItem.Tag,[Globalization.CultureInfo]::InvariantCulture)
  $script:crop=New-CropForRatio $ratio $script:Media.NaturalVideoWidth $script:Media.NaturalVideoHeight
  Refresh-CropOverlay
}
$script:CropBtn.Add_Click({
  if($script:duration -le 0){Set-Status '视频尚未加载，无法裁剪画面。' $true;return}
  if($null -eq $script:crop){Reset-Crop}
  $script:CropOverlay.Visibility='Visible';$script:CropTools.Visibility='Visible';Refresh-CropOverlay
  Refresh-CropPreview
  Set-Status '拖动框内移动，拖动上下左右或右下角调整画面大小。'
})
$script:CropRatio.Add_SelectionChanged({if($script:CropOverlay.Visibility -eq 'Visible'){Reset-Crop}})
$script:CropReset.Add_Click({$script:CropRatio.SelectedIndex=0;Reset-Crop;Set-Status '已恢复完整画面。'})
$script:CropDone.Add_Click({$script:CropOverlay.Visibility='Collapsed';$script:CropTools.Visibility='Collapsed';Refresh-CropPreview;Set-Status '预览和导出使用当前画面裁剪。'})
$script:VideoSurface.Add_SizeChanged({Refresh-CropPreview;if($script:CropOverlay.Visibility -eq 'Visible'){Refresh-CropOverlay}})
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
$script:Volume.Add_ValueChanged({$script:Media.Volume=[double]$script:Volume.Value})
$script:MuteBtn.Add_Click({$script:muted=-not $script:muted;$script:Media.IsMuted=$script:muted;$script:MuteBtn.Content.Source=$script:window.Resources[$(if($script:muted){'VolumeOffImage'}else{'VolumeOnImage'})];$script:MuteBtn.ToolTip=if($script:muted){'开启原声'}else{'关闭原声'};Set-Status $(if($script:muted){'原声已关闭，预览与导出均静音。'}else{'原声已开启。'})})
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
  if($script:timelineLayout){$position=Get-EditorTimelineTime $p.X}
  $remaining=$position
  for($i=0;$i -lt $script:clips.Count;$i++){
    $clip=$script:clips[$i];$length=Get-ClipDuration $clip
    if($remaining -lt $length -or $i -eq $script:clips.Count-1){break}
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
$script:RangeAllBtn.Add_Click({$script:draftRange='all';Update-RangeButtons})
$script:RangeSelectedBtn.Add_Click({$script:draftRange='selected';Update-RangeButtons})
$script:ChooseFolderBtn.Add_Click({
  Add-Type -AssemblyName System.Windows.Forms
  $dialog=New-Object System.Windows.Forms.FolderBrowserDialog
  $dialog.Description='选择视频保存位置'
  if([IO.Directory]::Exists($script:OutputLabel.Text)){$dialog.SelectedPath=$script:OutputLabel.Text}
  try { if($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){$script:OutputLabel.Text=$dialog.SelectedPath} } finally {$dialog.Dispose()}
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
$script:FolderBtn.Add_Click({try{if(-not [IO.Directory]::Exists($script:OutputLabel.Text)){throw '目录不存在，请重新选择。'};Start-Process -FilePath explorer.exe -ArgumentList ('"'+$script:OutputLabel.Text+'"')}catch{$script:SettingsError.Text=$_.Exception.Message}})
$script:SettingsBtn.Add_Click({Open-EditorSettings})
$script:CloseSettingsBtn.Add_Click({Close-EditorSettings})
$script:CancelSettingsBtn.Add_Click({Close-EditorSettings})
$script:ApplySettingsBtn.Add_Click({Apply-EditorSettings})
$script:editorKeyHandler=[System.Windows.Input.KeyEventHandler]{param($sender,$e)
  $focus=[System.Windows.Input.Keyboard]::FocusedElement
  $ctrl=([System.Windows.Input.Keyboard]::Modifiers -band [System.Windows.Input.ModifierKeys]::Control) -ne 0
  $action=Get-EditorKeyAction ([string]$e.Key) $ctrl $script:settingsOpen $script:fullScreen ($focus -is [System.Windows.Controls.TextBox])
  switch($action){'closeSettings'{Close-EditorSettings};'exitFullscreen'{Exit-EditorFullscreen};'undo'{Do-Undo};'redo'{Do-Redo};'merge'{Merge-Adjacent};'split'{Split-At-Playhead};'delete'{Delete-Selected};'play'{Toggle-Play}}
  if($action){$e.Handled=$true}
}
$script:window.AddHandler([System.Windows.Input.Keyboard]::PreviewKeyDownEvent,$script:editorKeyHandler,$true)
$script:window.Add_Loaded({
  try {
    Write-StartupMetric 'window-loaded'
    Update-TimelineZoom
    $script:Media.Source=[Uri]::new([System.IO.Path]::GetFullPath($VideoPath))
    $script:Media.Pause() # preroll; Play is gated by MediaOpened + warmup.
    $script:zoomTask=Start-EditorZoomRead $VideoPath $ClipRecExe $PrefetchedZoomPath
    $script:backgroundTimer.Start()
  }
  catch{Set-Status ('无法加载视频：'+$_.Exception.Message) $true}
})
$script:window.Add_ContentRendered({Write-StartupMetric 'window-interactive'})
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
  $script:editorClosed=$true
  Stop-PositionRendering
  $script:timer.Stop();$script:exportTimer.Stop();$script:waveTimer.Stop();$script:backgroundTimer.Stop();$script:exportResetTimer.Stop()
  Close-EditorZoomRead $script:zoomTask
  if($null -ne $script:waveProcess){try{if(-not $script:waveProcess.HasExited){$script:waveProcess.Kill()};$script:waveProcess.Dispose()}catch{}}
  foreach($p in @($script:waveJob,$script:wavePath,($script:waveJob+'.error.txt'))){if($p -and [IO.File]::Exists($p)){try{[IO.File]::Delete($p)}catch{}}}
  $script:Media.Stop()
  $script:positionPresenter.Dispose()
  Write-PlaybackDiagnostics
})
[void]$script:window.ShowDialog()
