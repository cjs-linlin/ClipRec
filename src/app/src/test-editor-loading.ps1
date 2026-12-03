param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
[void][IO.Directory]::CreateDirectory($TestRoot)
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
$source=[IO.File]::ReadAllText($path);$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','')
foreach($name in @('New-EditorAudioProcess','New-EditorExportProcess','Set-EditorMediaSource')){
 $function=$ast.Find({param($n)$n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq $name},$true)
 $source=$source.Replace($function.Extent.Text,('function '+$name+" {throw 'No media job/source allowed in loading test'}"))
}
$source=$source.Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $TestRoot 'must-not-launch.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($condition,[string]$message){if(-not $condition){throw $message};$script:checks++}
function Layout([int]$width,[int]$height){$v=$script:window.Content;$v.Measure([Windows.Size]::new($width,$height));$v.Arrange([Windows.Rect]::new(0,0,$width,$height));$v.UpdateLayout();[Windows.Threading.Dispatcher]::CurrentDispatcher.Invoke([Action]{},[Windows.Threading.DispatcherPriority]::Render)}
function Capture([string]$name,[int]$width,[int]$height){
 Layout $width $height
 $bmp=[Windows.Media.Imaging.RenderTargetBitmap]::new($width,$height,96,96,[Windows.Media.PixelFormats]::Pbgra32);$bmp.Render($script:window.Content)
 $encoder=[Windows.Media.Imaging.PngBitmapEncoder]::new();$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($bmp))
 $file=[IO.File]::Create((Join-Path $TestRoot $name));try{$encoder.Save($file)}finally{$file.Dispose()}
}
$script:NoVideo.Visibility='Visible';$script:mediaReady=$false;$script:mediaOpenFailed=$false
Set-EditorAudioControls $false;Set-Status '正在准备剪辑…'
Update-PreviewState
Assert ($script:CenterPlayBtn.Visibility -eq 'Collapsed' -and $script:PreviewLoadingIcon.Visibility -eq 'Visible') 'Loading overlapped play or hid its indicator'
Set-PreviewLoadingMotion $true $true
$clock=$script:previewLoadingClock
Assert ($null -ne $clock -and $script:PreviewLoadingIcon.RenderTransform.HasAnimatedProperties) 'Missing continuous loading clock'
Set-PreviewLoadingMotion $true $true
Assert ([object]::ReferenceEquals($clock,$script:previewLoadingClock)) 'Repeated state restarted the spinner'
$clock.Controller.Pause();$clock.Controller.SeekAlignedToLastTick([TimeSpan]::Zero,[Windows.Media.Animation.TimeSeekOrigin]::BeginTime)
Capture 'loading-760.png' 760 600
$clock.Controller.SeekAlignedToLastTick([TimeSpan]::FromMilliseconds(275),[Windows.Media.Animation.TimeSeekOrigin]::BeginTime)
Layout 760 600
$angle=$script:PreviewLoadingIcon.RenderTransform.Angle
Assert ($angle -gt 80 -and $angle -lt 100) ('Spinner did not advance a quarter turn: '+$angle)
Capture 'loading-frame2-760.png' 760 600
Capture 'loading-1360.png' 1360 860
$panel=$script:window.FindName('PreviewLoadingPanel');$origin=$panel.TranslatePoint([Windows.Point]::new(0,0),$script:VideoSurface)
Assert ($origin.X -ge 0 -and $origin.Y -ge 0 -and $origin.X+$panel.ActualWidth -le $script:VideoSurface.ActualWidth+1) 'Loading state escaped preview bounds'
Set-PreviewLoadingMotion $true $false
Assert ($null -eq $script:previewLoadingClock -and -not $script:PreviewLoadingIcon.RenderTransform.HasAnimatedProperties -and $script:PreviewLoadingIcon.Visibility -eq 'Visible') 'Reduced motion lost static feedback or retained animation'
$script:mediaReady=$true;$script:NoVideo.Visibility='Collapsed';Update-PreviewState;Layout 760 600
Assert ($script:CenterPlayBtn.Visibility -eq 'Visible' -and $script:PreviewLoadingIcon.Visibility -eq 'Collapsed' -and $null -eq $script:previewLoadingClock) 'Ready state retained loading or hid play'
Assert ($panel.Visibility -eq 'Collapsed') 'Ready loading container did not collapse'
$script:mediaReady=$false;$script:NoVideo.Visibility='Visible';$script:mediaOpenFailed=$false;Set-PreviewLoadingMotion $true $true
Fail-EditorMedia 'fixture preview failure';Layout 760 600
Assert ($script:NoVideo.Text -eq '无法加载预览' -and $script:NoVideo.Visibility -eq 'Visible' -and $script:PreviewLoadingIcon.Visibility -eq 'Collapsed' -and $null -eq $script:previewLoadingClock) 'Failure kept an endless loading spinner'
Capture 'failed-760.png' 760 600
$script:mediaOpenFailed=$false;$script:mediaReady=$false;Set-PreviewLoadingMotion $true $true
$script:window.Close()
Assert ($null -eq $script:previewLoadingClock -and -not $script:PreviewLoadingIcon.RenderTransform.HasAnimatedProperties) 'Close leaked loading clock'
Assert ($null -eq $script:Media.Source -and $null -eq $script:audioPrepareProcess -and $null -eq $script:waveProcess) 'Loading test opened media or child job'
Assert (-not $script:window.IsVisible -and [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -eq [IntPtr]::Zero) 'Loading test created a native window'
[IO.File]::WriteAllText((Join-Path $TestRoot 'result.json'),(@{checks=$script:checks;quarterTurn=$angle;sourceOpened=$false;nativeWindow=$false;playback=$false}|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
Write-Output ('PASS: '+$script:checks+' loading motion/state assertions; no media, native window or input.')
