param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$source=[IO.File]::ReadAllText($path);$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot)
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $TestRoot 'missing.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($value,[string]$name){if(-not $value){throw $name};$script:checks++}
function Copy-ExportedVideo([string]$path){if($script:failClipboard){throw 'clipboard unavailable'};$script:copiedPath=$path}
function Fake-Export([bool]$copy,[int]$code=0) {
 $script:exportCopy=$copy;$script:exportSettings=Copy-EditorSettings $script:appliedSettings;$script:exportSettings.openAfterSave=$false
 $script:exportPath=Join-Path $TestRoot 'output.mp4';$script:exportJob=Join-Path $TestRoot 'export.json'
 [IO.File]::WriteAllText($script:exportPath,'fixture');[IO.File]::WriteAllText($script:exportJob,'{}')
 $script:exportProcess=[pscustomobject]@{HasExited=$false;ExitCode=$code;disposed=$false}
 $script:exportProcess|Add-Member -MemberType ScriptMethod -Name Dispose -Value {$this.disposed=$true}
 Set-ExportButtonFeedback 'busy' $copy
}
$visual=$script:window.Content
$visual.Measure([Windows.Size]::new(1360,860));$visual.Arrange([Windows.Rect]::new(0,0,1360,860));$visual.UpdateLayout()
$copyWidth=$script:CopyBtn.ActualWidth;$saveWidth=$script:SaveBtn.ActualWidth
$script:duration=2;$script:clips.Add([pscustomobject]@{Start=0.0;End=2.0})
foreach($copy in @($true,$false)) {
 Fake-Export $copy
 $button=if($copy){$script:CopyBtn}else{$script:SaveBtn};$icon=if($copy){$script:CopyBusyIcon}else{$script:SaveBusyIcon};$label=if($copy){$script:CopyButtonLabel}else{$script:SaveButtonLabel}
 Assert (-not $script:CopyBtn.IsEnabled -and -not $script:SaveBtn.IsEnabled) 'Duplicate export is enabled'
 Assert ($button.Tag -eq 'busy' -and $icon.Visibility -eq 'Visible') 'Inline gear is missing'
 Assert ($label.Text -eq $(if($copy){'复制中…'}else{'保存中…'})) 'Busy copy mismatch'
 $visual.UpdateLayout()
 Assert ($script:CopyBtn.ActualWidth -eq $copyWidth -and $script:SaveBtn.ActualWidth -eq $saveWidth) 'Header moved during loading'
 $surface=$button.Template.FindName('Surface',$button)
 Assert ($surface.Background -is [Windows.Media.LinearGradientBrush]) 'Loading background is not a gray gradient'
 Assert ($button.Opacity -eq 1) 'Busy state is faded by disabled opacity'
 if([Windows.SystemParameters]::ClientAreaAnimation){Assert $icon.RenderTransform.HasAnimatedProperties 'Gear does not rotate'}
 Complete-EditorExport
 Assert ($button.Tag -eq 'busy') 'Pending process ended loading early'
 $before=$script:exportProcess;Begin-Export (-not $copy)
 Assert ([object]::ReferenceEquals($before,$script:exportProcess)) 'Duplicate click replaced the active job'
 $script:exportProcess.HasExited=$true;Begin-Export (-not $copy)
 Assert ([object]::ReferenceEquals($before,$script:exportProcess)) 'Exited job was replaced before completion handling'
 Complete-EditorExport
 Assert ($before.disposed -and $null -eq $script:exportProcess) 'Finished process was not released'
 Assert ($script:CopyBtn.IsEnabled -and $script:SaveBtn.IsEnabled) 'Buttons stayed disabled after success'
 Assert ($label.Text -eq $(if($copy){'已复制'}else{'已保存'})) 'Completion appeared on the wrong button'
 Assert (-not $icon.RenderTransform.HasAnimatedProperties) 'Completed gear still animates'
 Assert (-not [IO.File]::Exists($script:exportJob)) 'Completed job leaked'
 if($copy){Assert ($script:copiedPath -eq $script:exportPath) 'Copy did not use exported video'}
 $bitmap=[Windows.Media.Imaging.RenderTargetBitmap]::new(1360,860,96,96,[Windows.Media.PixelFormats]::Pbgra32)
 # Capture the actual busy control template without showing a native window.
 Set-ExportButtonFeedback 'busy' $copy;$visual.UpdateLayout();$bitmap.Render($visual)
 $encoder=[Windows.Media.Imaging.PngBitmapEncoder]::new();$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($bitmap))
 $stream=[IO.File]::Create((Join-Path $TestRoot $(if($copy){'copy-loading.png'}else{'save-loading.png'})));try{$encoder.Save($stream)}finally{$stream.Dispose()}
 Set-ExportButtonFeedback 'success' $copy
 $pump=[Windows.Threading.DispatcherFrame]::new();$stop=[Windows.Threading.DispatcherTimer]::new();$stop.Interval=[TimeSpan]::FromMilliseconds(1700)
 $stop.Add_Tick({$stop.Stop();$pump.Continue=$false});$stop.Start();[Windows.Threading.Dispatcher]::PushFrame($pump)
 Assert ($script:CopyButtonLabel.Text -eq '复制视频' -and $script:SaveButtonLabel.Text -eq '保存视频') 'Success did not reset after 1.5 seconds'
}
Fake-Export $true 1;$script:exportProcess.HasExited=$true;Complete-EditorExport
Assert ($script:CopyButtonLabel.Text -eq '复制视频' -and $script:CopyBtn.IsEnabled) 'Export failure cannot retry'
$script:failClipboard=$true;Fake-Export $true;$script:exportProcess.HasExited=$true;Complete-EditorExport
Assert ($script:Status.Text -like '*复制失败*' -and $script:CopyButtonLabel.Text -eq '复制视频') 'Clipboard failure was reported as success'
Assert ($script:CopyBtn.IsEnabled -and $null -eq $script:exportProcess) 'Clipboard failure did not recover'
Begin-Export $false
Assert ($script:Status.Text -like '*导出启动失败*' -and $script:SaveBtn.IsEnabled -and $script:SaveButtonLabel.Text -eq '保存视频') 'Process launch failure did not restore inline state'
Assert (-not $script:exportTimer.IsEnabled -and -not $script:exportFeedbackTimer.IsEnabled) 'Failure left feedback timers running'
Assert (-not $script:window.IsVisible -and [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -eq [IntPtr]::Zero) 'Test displayed a native window'
$script:timer.Stop();$script:waveTimer.Stop();$script:positionPresenter.Dispose();$script:window.Close()
Write-Output ('PASS: '+$script:checks+' export feedback assertions; no native window, clipboard write or recording.')
