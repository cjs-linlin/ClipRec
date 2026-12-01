function Get-AdjacentClipTarget($clips,[double]$source,[int]$direction) {
  if($clips.Count -eq 0){return $null}
  $current=$clips.Count-1
  for($i=0;$i -lt $clips.Count;$i++) {
    $parts=@(Get-ClipParts $clips[$i])
    if($source -lt [double]$parts[0].Start){$current=$i;break}
    $inside=$false
    foreach($part in $parts){if($source -ge [double]$part.Start -and $source -lt ([double]$part.End-0.000001)){$inside=$true;break}}
    if($inside){$current=$i;break}
  }
  $index=[Math]::Max(0,[Math]::Min($clips.Count-1,$current+$direction))
  return @{index=$index;source=[double](@(Get-ClipParts $clips[$index])[0].Start)}
}
function Get-EditorKeyAction([string]$key,[bool]$control,[bool]$settingsOpen,[bool]$fullScreen,[bool]$textInput) {
  if($key -eq 'Escape') { if($settingsOpen){return 'closeSettings'};if($fullScreen){return 'exitFullscreen'} }
  if($settingsOpen -or $textInput){return ''}
  if($control){if($key -eq 'Z'){return 'undo'};if($key -eq 'Y'){return 'redo'};if($key -eq 'M'){return 'merge'};return ''}
  switch($key){'S'{return 'split'};'Delete'{return 'delete'};'Space'{return 'play'}}
  return ''
}
function Get-ExportCompletionAction([bool]$success,[bool]$copy,[bool]$openAfterSave) {
  if(-not $success){return 'failed'}
  if($copy){return 'copy'}
  if($openAfterSave){return 'openDirectory'}
  return 'saved'
}
function Get-EditorWindowSnapshot($window) {
  $bounds=$window.RestoreBounds
  if([string]$window.WindowState -eq 'Normal'){$left=$window.Left;$top=$window.Top;$width=$window.Width;$height=$window.Height}
  else {$left=$bounds.Left;$top=$bounds.Top;$width=$bounds.Width;$height=$bounds.Height}
  return @{state=$window.WindowState;left=$left;top=$top;width=$width;height=$height;style=$window.WindowStyle;resize=$window.ResizeMode;topmost=$window.Topmost}
}
function Restore-EditorWindow($window,$snapshot) {
  $window.WindowState='Normal'
  $window.WindowStyle=$snapshot.style;$window.ResizeMode=$snapshot.resize;$window.Topmost=$snapshot.topmost
  $window.Left=$snapshot.left;$window.Top=$snapshot.top;$window.Width=$snapshot.width;$window.Height=$snapshot.height
  $window.WindowState=$snapshot.state
}
