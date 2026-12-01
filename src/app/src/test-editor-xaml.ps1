param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$path=Join-Path $appRoot 'NativeEditor.ps1'
$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
$source=[IO.File]::ReadAllText($path)
$trapAst=$ast.Find({param($node) $node -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trapAst.Extent.Text,'')
$show='[void]$script:window.ShowDialog()'
if(-not $source.Contains($show)){throw 'No explicit editor entry found'}
$source=$source.Replace($show,'')
$source=$source.Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot)
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $appRoot 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
if($script:window.IsVisible -or [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -ne [IntPtr]::Zero){throw 'Test must not create a native window'}
if($null -ne $script:exportProcess -or $null -ne $script:waveProcess){throw 'Test must not launch media jobs'}
foreach($name in $controlNames){if($null -eq $script:window.FindName($name)){throw ('Missing control '+$name)}}
if($script:window.Icon.PixelWidth -ne 256){throw 'Window icon must use the largest ICO frame'}
$script:duration=10;$script:clips.Add([pscustomobject]@{Start=0.0;End=3.5});$script:clips.Add([pscustomobject]@{Start=3.5;End=10.0})
$script:window.Content.Measure([Windows.Size]::new(1360,832));$script:window.Content.Arrange([Windows.Rect]::new(0,0,1360,832));$script:window.Content.UpdateLayout()
Sync-UI
Open-EditorSettings
$script:OutputLabel.Text=Join-Path $TestRoot 'cancelled';$script:draftRange='selected'
Close-EditorSettings
if($script:appliedSettings.outputDir -eq $script:OutputLabel.Text -or $script:ExportRange.SelectedIndex -ne 0){throw 'Cancel applied draft'}
Open-EditorSettings
$script:Resolution.SelectedIndex=1;$script:FrameRate.SelectedIndex=2;$script:draftRange='selected';Apply-EditorSettings
if($script:settingsOpen -or $script:appliedSettings.height -ne 720 -or $script:appliedSettings.fps -ne 30 -or $script:ExportRange.SelectedIndex -ne 1){throw 'Apply transaction failed'}
Open-EditorSettings
$script:OutputLabel.Text=Join-Path $TestRoot 'missing';Apply-EditorSettings
if(-not $script:settingsOpen -or -not $script:SettingsError.Text){throw 'Invalid directory must keep dialog open'}
Close-EditorSettings
if([Windows.Interop.WindowInteropHelper]::new($script:window).Handle -ne [IntPtr]::Zero){throw 'Test created native window'}
$root=$script:window.Content
function Save-Offscreen([string]$file){
 $root.Measure([Windows.Size]::new(1360,832));$root.Arrange([Windows.Rect]::new(0,0,1360,832));$root.UpdateLayout()
 $bitmap=New-Object Windows.Media.Imaging.RenderTargetBitmap(1360,832,96,96,[Windows.Media.PixelFormats]::Pbgra32);$bitmap.Render($root)
 $encoder=New-Object Windows.Media.Imaging.PngBitmapEncoder;$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($bitmap));$stream=[IO.File]::Create($file);try{$encoder.Save($stream)}finally{$stream.Dispose()}
}
Save-Offscreen (Join-Path $TestRoot 'main-offscreen.png')
if($script:Timeline.ActualWidth -lt 1000){throw 'Timeline did not fill viewport'}
Open-EditorSettings;Save-Offscreen (Join-Path $TestRoot 'settings-offscreen.png');Close-EditorSettings
$script:window.Close()
Write-Output ('XAML wiring and settings integration passed: '+$controlNames.Count+' controls; no native window or media process created. Offscreen images are layout-only.')
