param([Parameter(Mandatory=$true)][string]$Fixture,[Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors.Count){throw $errors[0]}
$source=[IO.File]::ReadAllText($path);$trap=$ast.Find({param($n)$n -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot)
$env:CLIPREC_G2_TEST_PROFILE='';$env:CLIPREC_EDITOR_TRACE_PATH=''
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir (Join-Path $TestRoot 'exports') -ClipRecExe (Join-Path $appRoot 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($condition,[string]$name){if(-not $condition){throw $name};$script:checks++}
function Near([double]$a,[double]$b,[string]$name){Assert ([Math]::Abs($a-$b) -lt 0.00000001) ($name+': '+$a+' != '+$b)}
function New-TestModel($p){
 $phases=[Collections.Generic.List[ClipRecZoomPhase]]::new()
 foreach($item in $p.phases){$phases.Add([ClipRecZoomPhase]::FromBinary64([string[]]$item.binary64))}
 return [ClipRecZoomModel]::new($p.width,$p.height,([ClipRecZoomPhase]::Decode([string]$p.binary64[0])),([ClipRecZoomPhase]::Decode([string]$p.binary64[1])),$p.spec.dimensionQuantum,$phases.ToArray())
}
$fixtureData=[IO.File]::ReadAllText($Fixture)|ConvertFrom-Json
foreach($case in $fixtureData.cases){
 $model=New-TestModel $case.program
 foreach($sample in $case.samples){
  $seconds=[ClipRecZoomPhase]::Decode([string]$sample.binary64)
  $m=$model.Evaluate($seconds);$v=$sample.viewport
  Near $m.M11 $v.sx ($case.name+' sx');Near $m.M22 $v.sy ($case.name+' sy')
  Near $m.OffsetX $v.tx ($case.name+' tx');Near $m.OffsetY $v.ty ($case.name+' ty')
 }
}
Assert ($fixtureData.cases.Count -ge 4) 'Insufficient independent shared cases'
$epsilon=[ClipRecZoomPhase]::Decode([string]$fixtureData.cases[0].program.binary64[1])
$threshold=1.0+$epsilon;$thresholdBits=[BitConverter]::DoubleToInt64Bits($threshold)
foreach($delta in @(-1,0,1)){
 $phase=[ClipRecZoomPhase]::new();$phase.Start=0;$phase.End=1;$phase.Origin=0
 $phase.S=[double[]]@([BitConverter]::Int64BitsToDouble($thresholdBits+$delta),0,0,0);$phase.TX=[double[]]@(0,0,0,0);$phase.TY=[double[]]@(0,0,0,0)
 $edgeModel=[ClipRecZoomModel]::new(640,360,1,$epsilon,2,[ClipRecZoomPhase[]]@($phase))
 $expected=if($delta -le 0){1.0}else{642.0/640}
 Near $edgeModel.Evaluate(0.5).M11 $expected 'Identity epsilon exact/adjacent binary64 boundary'
}
$visual=$script:window.Content;$visual.Measure([Windows.Size]::new(1360,860));$visual.Arrange([Windows.Rect]::new(0,0,1360,860));$visual.UpdateLayout()
$model=New-TestModel $fixtureData.cases[0].program
$script:positionPresenter.SetZoom($model,$script:ZoomCanvas)
$script:positionPresenter.SetSegments([double[]]@(0),[double[]]@($model.Duration),[double[]]@(0),$model.Duration)
$sample=$fixtureData.cases[0].samples|Where-Object{$_.viewport.sx -gt 1}|Select-Object -First 1
Assert ($null -ne $sample) 'Fixture has no active zoom'
$script:positionPresenter.NotifySeek([ClipRecZoomPhase]::Decode([string]$sample.binary64))
$zoomTransform=$script:Media.RenderTransform
$clip=$script:ZoomCanvas.Clip.Rect
Near $zoomTransform.Matrix.M11 $sample.viewport.sx 'Paused seek must evaluate zoom'
Near $zoomTransform.Matrix.OffsetX ($clip.X*(1-$sample.viewport.sx)+$sample.viewport.tx*$clip.Width) 'Letterbox x transform'
Near $zoomTransform.Matrix.OffsetY ($clip.Y*(1-$sample.viewport.sy)+$sample.viewport.ty*$clip.Height) 'Letterbox y transform'
Assert ([object]::ReferenceEquals($script:ZoomViewport.Children[0],$script:ZoomCanvas)) 'Fixed canvas clip must precede static crop'
Assert ([object]::ReferenceEquals($script:ZoomCanvas.Children[0],$script:Media)) 'Zoom must affect media inside fixed viewport'
$saved=$script:window;$script:window=[pscustomobject]@{IsVisible=$true;WindowState='Normal'};$script:playing=$true;$script:mediaReady=$true;$script:fullScreen=$true
Update-PositionRendering;Assert $script:positionPresenter.IsRunning 'Fullscreen zoom renderer must remain active'
$script:positionPresenter.SetZoom($null,$script:ZoomCanvas);Update-PositionRendering;Assert (-not $script:positionPresenter.IsRunning) 'Legacy fullscreen must keep prior lifecycle'
$script:window=$saved
Assert ([Windows.Interop.WindowInteropHelper]::new($saved).Handle -eq [IntPtr]::Zero) 'Native window created'
Assert ($null -eq $script:exportProcess -and $null -eq $script:waveProcess) 'Media jobs started'
$warningJob=Join-Path $TestRoot 'warning-job.json'
Assert ((Read-EditorExportWarning $warningJob) -eq '') 'Legacy export must not invent a warning'
[IO.File]::WriteAllText(($warningJob+'.warning.txt'),'zoom disabled: invalid sidecar',[Text.UTF8Encoding]::new($false))
Assert ((Read-EditorExportWarning $warningJob) -eq 'zoom disabled: invalid sidecar') 'Export warning must reach the editor'
[IO.File]::Delete($warningJob+'.warning.txt')
$saved.Close()
Write-Output ('PASS: '+$script:checks+' shared Go/C# zoom and WPF composition assertions; no native window, no input hooks, no desktop capture.')
