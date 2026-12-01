function New-EditorSettings([string]$defaultDirectory) {
  return @{outputDir=$defaultDirectory;height=0;fps=0;openAfterSave=$true}
}
function Copy-EditorSettings($settings) {
  return @{outputDir=[IO.Path]::GetFullPath([string]$settings.outputDir);height=[int]$settings.height;fps=[int]$settings.fps;openAfterSave=[bool]$settings.openAfterSave}
}
function Test-EditorSettings($settings) {
  $directory=[string]$settings.outputDir
  if([string]::IsNullOrWhiteSpace($directory) -or -not ($directory -match '^[a-zA-Z]:[\\/]' -or $directory -match '^\\\\[^\\/]+[\\/][^\\/]+(?:[\\/]|$)')){throw '请选择完整的保存目录（含盘符或网络共享）。'}
  if(@(0,720,1080) -notcontains $settings.height){throw '不支持的分辨率。'}
  if(@(0,24,30,60) -notcontains $settings.fps){throw '不支持的帧率。'}
  if($settings.openAfterSave -isnot [bool]){throw '导出后打开目录选项无效。'}
}
function Resolve-EditorDirectory([string]$preferred,[string]$fallback) {
  if(-not [string]::IsNullOrWhiteSpace($preferred) -and [IO.Directory]::Exists($preferred)) {
    return @{path=[IO.Path]::GetFullPath($preferred);warning=''}
  }
  try {
    if([string]::IsNullOrWhiteSpace($fallback)){throw '未设置默认目录'}
    [void][IO.Directory]::CreateDirectory($fallback)
    return @{path=[IO.Path]::GetFullPath($fallback);warning=('保存目录不存在，已回退到默认目录：'+$fallback)}
  } catch { return @{path='';warning=('保存目录不可用，请在设置中重新选择目录。'+$_.Exception.Message)} }
}
function Read-EditorSettings([string]$path,[string]$defaultDirectory) {
  $value=New-EditorSettings $defaultDirectory
  $warning=''
  if([IO.File]::Exists($path)) {
    try {
      $saved=[IO.File]::ReadAllText($path,[Text.Encoding]::UTF8)|ConvertFrom-Json
      $value=@{outputDir=$saved.outputDir;height=$saved.height;fps=$saved.fps;openAfterSave=$saved.openAfterSave}
      Test-EditorSettings $value
    } catch { $value=New-EditorSettings $defaultDirectory;$warning='无法读取导出设置，已使用默认值。' }
  }
  $directory=Resolve-EditorDirectory ([string]$value.outputDir) $defaultDirectory
  if($directory.path){$value.outputDir=$directory.path}
  if($directory.warning){$warning=($warning+' '+$directory.warning).Trim()}
  return @{settings=(Copy-EditorSettings $value);warning=$warning}
}
function Save-EditorSettings([string]$path,$settings) {
  Test-EditorSettings $settings
  if(-not [IO.Directory]::Exists($settings.outputDir)){throw '保存目录不存在，请选择有效目录。'}
  $parent=[IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($path))
  [void][IO.Directory]::CreateDirectory($parent)
  $temporary=Join-Path $parent ([IO.Path]::GetRandomFileName())
  $backup=$temporary+'.backup'
  try {
    $json=(Copy-EditorSettings $settings)|ConvertTo-Json -Compress
    [IO.File]::WriteAllText($temporary,$json,[Text.UTF8Encoding]::new($false))
    if([IO.File]::Exists($path)){[IO.File]::Replace($temporary,$path,$backup)}else{[IO.File]::Move($temporary,$path)}
  } finally { foreach($file in @($temporary,$backup)){if([IO.File]::Exists($file)){try{[IO.File]::Delete($file)}catch{}}} }
}
function Submit-EditorSettings([string]$path,$draft) {
  Test-EditorSettings $draft
  $candidate=Copy-EditorSettings $draft
  Save-EditorSettings $path $candidate
  return $candidate
}
