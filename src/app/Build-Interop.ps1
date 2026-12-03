param([string]$OutputPath = '')
$ErrorActionPreference='Stop'
if($PSVersionTable.PSVersion.Major -ne 5 -or [Environment]::Version.Major -ne 4){throw 'Use Windows PowerShell 5.1 -NoProfile -STA to build the WPF runtime.'}
if(-not $OutputPath){$OutputPath=Join-Path $PSScriptRoot 'ClipRec.Interop.dll'}
$OutputPath=[IO.Path]::GetFullPath($OutputPath)
$parent=[IO.Path]::GetDirectoryName($OutputPath)
if(-not [IO.Directory]::Exists($parent)){throw 'Output directory does not exist.'}
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
$playback=Join-Path $PSScriptRoot 'EditorPlayback.cs';$zoom=Join-Path $PSScriptRoot 'EditorZoom.cs'
$playbackHash=(Get-FileHash -LiteralPath $playback -Algorithm SHA256).Hash
$zoomHash=(Get-FileHash -LiteralPath $zoom -Algorithm SHA256).Hash
$work=Join-Path $parent ('.cliprec-interop-'+[Guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($work)
try {
 $metadata=Join-Path $work 'EditorBuild.cs';$candidate=Join-Path $work 'ClipRec.Interop.dll'
 [IO.File]::WriteAllText($metadata,('public static class ClipRecEditorBuild { public const string PlaybackSha256="'+$playbackHash+'"; public const string ZoomSha256="'+$zoomHash+'"; }'),[Text.UTF8Encoding]::new($false))
 $references=@('System.dll','System.Core.dll',[Windows.FrameworkElement].Assembly.Location,[Windows.UIElement].Assembly.Location,[Windows.DependencyObject].Assembly.Location,[System.Xaml.XamlReader].Assembly.Location)
 Add-Type -Path @((Join-Path $PSScriptRoot 'src\ClipRecInterop.cs'),$playback,$zoom,$metadata) -ReferencedAssemblies $references -OutputAssembly $candidate -OutputType Library
 $assembly=[Reflection.Assembly]::ReflectionOnlyLoad([IO.File]::ReadAllBytes($candidate))
 foreach($name in @('ClipRecTaskbarIdentity','ClipRecPlaybackPresenter','ClipRecZoomModel','ClipRecEditorBuild')){if(-not $assembly.GetType($name)){throw ('Missing runtime type: '+$name)}}
 $build=$assembly.GetType('ClipRecEditorBuild')
 if($build.GetField('PlaybackSha256').GetRawConstantValue() -ne $playbackHash -or $build.GetField('ZoomSha256').GetRawConstantValue() -ne $zoomHash){throw 'Compiled source fingerprint mismatch.'}
 Copy-Item -LiteralPath $candidate -Destination $OutputPath -Force
 [pscustomobject]@{path=$OutputPath;sha256=(Get-FileHash -LiteralPath $OutputPath -Algorithm SHA256).Hash;playbackSha256=$playbackHash;zoomSha256=$zoomHash}
} finally {
 $full=[IO.Path]::GetFullPath($work)
 if($full.StartsWith($parent+'\',[StringComparison]::OrdinalIgnoreCase) -and [IO.Path]::GetFileName($full) -match '^\.cliprec-interop-[0-9a-f]{32}$'){Remove-Item -LiteralPath $full -Recurse -Force}
}
