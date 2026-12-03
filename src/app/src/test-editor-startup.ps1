param([Parameter(Mandatory=$true)][string]$TestRoot,[ValidateSet('normal','early','init-failure','mismatch','legacy','missing-source','missing-source-child')][string]$Scenario='early')
$ErrorActionPreference='Stop'
function Get-FileHash {throw 'Startup must not depend on the optional Get-FileHash function'}
$appRoot=Split-Path $PSScriptRoot
[void][IO.Directory]::CreateDirectory($TestRoot)
$env:TEMP=$TestRoot;$env:TMP=$TestRoot
$script:checks=0;$script:starts=0;$script:stdinClosed=0;$script:waited=0;$script:lastWorker=$null;$script:window=$null
function Assert($condition,[string]$message){if(-not $condition){throw $message};$script:checks++}
$script:lifecyclePath=Join-Path $TestRoot 'lifecycle.json'
function Write-WorkerLifecycle {
 [IO.File]::WriteAllText($script:lifecyclePath,(@{starts=$script:starts;stdinClosed=$script:stdinClosed;waited=$script:waited;disposed=($null -ne $script:lastWorker -and $script:lastWorker.disposed);directory=$script:audioPrepareDirectory;windowCreated=($null -ne $script:window)}|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
}
if($Scenario -eq 'missing-source'){
 $childRoot=Join-Path $TestRoot 'child';[void][IO.Directory]::CreateDirectory($childRoot)
 $info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=Join-Path $PSHOME 'powershell.exe'
 $info.Arguments='-NoProfile -STA -ExecutionPolicy Bypass -File "'+$PSCommandPath+'" -TestRoot "'+$childRoot+'" -Scenario missing-source-child';$info.UseShellExecute=$false;$info.CreateNoWindow=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 $child=[Diagnostics.Process]::Start($info)
 try{
  $stdout=$child.StandardOutput.ReadToEndAsync();$stderr=$child.StandardError.ReadToEndAsync()
  if(-not $child.WaitForExit(20000)){$child.Kill();$child.WaitForExit();throw 'Fake-worker missing-source child timed out'}
  [IO.File]::WriteAllText((Join-Path $TestRoot 'child.log'),($stdout.GetAwaiter().GetResult()+$stderr.GetAwaiter().GetResult()))
  Assert ($child.ExitCode -eq 1) 'Missing-source branch did not retain its real exit'
 }finally{$child.Dispose()}
 $life=[IO.File]::ReadAllText((Join-Path $childRoot 'lifecycle.json'))|ConvertFrom-Json
 Assert ($life.starts -eq 1) 'Missing-source child did not start exactly one worker'
 Assert ($life.stdinClosed -eq 1 -and $life.waited -eq 1 -and $life.disposed) 'Missing-source exit skipped EOF/wait/dispose'
 Assert (-not [IO.Directory]::Exists($life.directory)) 'Missing-source exit leaked owned directory'
 Assert (-not $life.windowCreated) 'Missing-source exit created a window'
 Assert ([IO.File]::ReadAllText((Join-Path $childRoot 'source.mp4')) -eq 'read-only source sentinel') 'Missing-source test changed original sentinel'
 [IO.File]::WriteAllText((Join-Path $TestRoot 'result.json'),(@{scenario=$Scenario;checks=$script:checks;realChildExit=1;sourceOpened=$false;nativeWindow=$false}|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
 Write-Output ('PASS: missing-source '+$script:checks+' real-exit assertions; fake worker, no media/native window.')
 return
}
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
$source=[IO.File]::ReadAllText($path)
$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$safeTrap=$trap.Extent.Text -replace '(?m)^.*MessageBox.*\r?\n',''
$safeTrap=$safeTrap.Replace('exit 1','throw')
$source=$source.Replace($trap.Extent.Text,$safeTrap)
$factory=$ast.Find({param($n)$n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq 'New-EditorAudioProcess'},$true)
$fake=@'
function New-EditorAudioProcess([Diagnostics.ProcessStartInfo]$info) {
 Assert (-not $info.UseShellExecute -and $info.CreateNoWindow -and $info.RedirectStandardInput) 'Worker lost hidden/cooperative input policy'
 $script:starts++;$script:startedBeforeWindow=($null -eq $script:window)
 $pipe=[pscustomobject]@{};$pipe|Add-Member ScriptMethod Close {$script:stdinClosed++;$script:lastWorker.HasExited=$true;Write-WorkerLifecycle}
 $p=[pscustomobject]@{HasExited=$false;StandardInput=$pipe;disposed=$false}
 $p|Add-Member ScriptMethod WaitForExit {param($timeout);$script:waited++;$this.HasExited=$true;Write-WorkerLifecycle;return $true}
 $p|Add-Member ScriptMethod Dispose {$this.disposed=$true;Write-WorkerLifecycle}
 $script:lastWorker=$p
 return $p
}
'@
$source=$source.Replace($factory.Extent.Text,$fake)
if($Scenario -eq 'init-failure'){$source=$source.Replace('Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Xaml',"throw 'expected startup failure'`nAdd-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Xaml")}
if($Scenario -eq 'missing-source-child'){
 $source=$source.Replace('if (-not [System.IO.File]::Exists($VideoPath)) {','if ($true) {')
 $source=$source -replace '(?m)^.*\[System.Windows.MessageBox\]::Show.*\r?\n',''
}
if($Scenario -eq 'mismatch'){
 $changed=Join-Path $TestRoot 'changed.cs';[IO.File]::WriteAllText($changed,'// changed source')
 $source=$source.Replace("(Join-Path `$PSScriptRoot 'EditorPlayback.cs')",("'"+$changed.Replace("'","''")+"'"))
}
if($Scenario -eq 'legacy'){
 $legacy=Join-Path $TestRoot 'legacy.dll'
 $info=[Diagnostics.ProcessStartInfo]::new();$info.FileName=Join-Path ([Runtime.InteropServices.RuntimeEnvironment]::GetRuntimeDirectory()) 'csc.exe'
 $info.Arguments='/nologo /target:library /out:"'+$legacy+'" "'+(Join-Path $appRoot 'src\ClipRecInterop.cs')+'"';$info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $compiler=[Diagnostics.Process]::Start($info)
 try{if(-not $compiler.WaitForExit(10000) -or $compiler.ExitCode -ne 0){throw 'Legacy fixture compiler failed'}}finally{$compiler.Dispose()}
 $source=$source.Replace("Join-Path `$PSScriptRoot 'ClipRec.Interop.dll'",("'"+$legacy.Replace("'","''")+"'"))
}
$source=$source.Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
$video=Join-Path $TestRoot 'source.mp4';[IO.File]::WriteAllText($video,'read-only source sentinel')
$signal=if($Scenario -in @('early','init-failure','missing-source-child')){Join-Path $TestRoot 'ready.signal'}else{''}
$caught=''
try{. ([scriptblock]::Create($source)) -VideoPath $video -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $TestRoot 'must-not-launch.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json') -ReadySignal $signal}catch{$caught=$_.Exception.Message}
if($Scenario -in @('init-failure','mismatch')){
 Assert ([bool]$caught) 'Expected initialization failure was swallowed'
 $diagnostic=[IO.File]::ReadAllText((Join-Path $TestRoot 'ClipRec-editor-error.log'))
 if($Scenario -eq 'mismatch'){Assert ($diagnostic -like '*do not match*') 'Source mismatch did not fail clearly';Assert ($script:starts -eq 0) 'Non-handoff mismatch launched worker'}
 else{
  Assert ($diagnostic -like '*expected startup failure*') 'Injected initialization failure changed'
  Assert ($script:starts -eq 1 -and $script:startedBeforeWindow) 'Worker did not precede WPF initialization'
  Assert ($script:lastWorker.disposed -and $script:stdinClosed -eq 1 -and $script:waited -eq 1) 'Initialization failure skipped EOF/wait/dispose'
  Assert (-not [IO.Directory]::Exists($script:audioPrepareDirectory)) 'Initialization failure leaked owned cache'
 }
 Assert ($null -eq $script:window) 'Failure created a window'
} else{
 Assert (-not $caught) ('Unexpected initialization failure: '+$caught)
 Assert ($null -eq $script:Media.Source -and -not $script:window.IsVisible -and [Windows.Interop.WindowInteropHelper]::new($script:window).Handle -eq [IntPtr]::Zero) 'Test opened media or a native window'
 if($Scenario -eq 'early'){
  Assert ($script:starts -eq 1 -and $script:startedBeforeWindow -and -not $script:audioPreparationPending) 'Early worker state was reset'
  $worker=$script:audioPrepareProcess;Start-EditorAudioPreparation;Start-EditorAudioPreparation
  Assert ($script:starts -eq 1 -and [object]::ReferenceEquals($worker,$script:audioPrepareProcess)) 'Loaded duplicated handoff worker'
  Assert ($script:audioPreparationPending -and -not $script:Header.IsEnabled -and $null -eq $script:Media.Source) 'Pending handoff enabled editing/source too soon'
 } else{Assert ($script:starts -eq 0) 'Non-handoff path was made eager'}
 if($Scenario -eq 'legacy'){Assert (-not ('ClipRecEditorBuild' -as [type]) -and ('ClipRecPlaybackPresenter' -as [type]) -and ('ClipRecZoomModel' -as [type])) 'Legacy runtime did not compile both playback types'}
 else{Assert ([ClipRecPlaybackPresenter].Assembly -eq [ClipRecEditorBuild].Assembly -and [ClipRecZoomModel].Assembly -eq [ClipRecEditorBuild].Assembly) 'Runtime compiled instead of using the prebuilt assembly'}
 $owned=$script:audioPrepareDirectory;$script:window.Close()
 if($Scenario -eq 'early'){Assert ($script:lastWorker.disposed -and $script:stdinClosed -eq 1 -and $script:waited -eq 1 -and -not [IO.Directory]::Exists($owned)) 'Close did not clean the early worker'}
}
Assert ([IO.File]::ReadAllText($video) -eq 'read-only source sentinel') 'Original source changed'
[IO.File]::WriteAllText((Join-Path $TestRoot 'result.json'),(@{scenario=$Scenario;checks=$script:checks;workerStarts=$script:starts;sourceOpened=$false;nativeWindow=$false}|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
Write-Output ('PASS: '+$Scenario+' '+$script:checks+' startup assertions; fake worker, no media/native window.')
