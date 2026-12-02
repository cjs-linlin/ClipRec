param([Parameter(Mandatory=$true)][string]$TestRoot)
$ErrorActionPreference='Stop'
$appRoot=Split-Path $PSScriptRoot
Add-Type -AssemblyName PresentationFramework,PresentationCore,WindowsBase,System.Xaml
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class ClipRecTaskbarReadback {
 [StructLayout(LayoutKind.Sequential,Pack=4)] struct Key { public Guid Format; public uint Id; }
 [StructLayout(LayoutKind.Explicit,Size=24)] struct Value { [FieldOffset(0)]public ushort Type; [FieldOffset(8)]public IntPtr Text; }
 [ComImport,Guid("886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
 interface Store { void GetCount(out uint count);void GetAt(uint i,out Key key);void GetValue(ref Key key,out Value value);void SetValue(ref Key key,ref Value value);void Commit(); }
 [DllImport("shell32.dll",PreserveSig=false)]static extern void SHGetPropertyStoreForWindow(IntPtr window,ref Guid iid,out Store store);
 [DllImport("ole32.dll")]static extern int PropVariantClear(ref Value value);
 [DllImport("user32.dll")]public static extern bool IsWindowVisible(IntPtr window);
 public static string Read(IntPtr window,uint id){
  Store store;Guid iid=typeof(Store).GUID;SHGetPropertyStoreForWindow(window,ref iid,out store);
  try {Key key=new Key{Format=new Guid("9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3"),Id=id};Value value;store.GetValue(ref key,out value);
   try {if(value.Type==0)return null;if(value.Type!=31)throw new Exception("Unexpected property type "+value.Type);return Marshal.PtrToStringUni(value.Text);}finally{PropVariantClear(ref value);}
  }finally{Marshal.ReleaseComObject(store);}
 }
}
'@
$path=Join-Path $appRoot 'NativeEditor.ps1';$tokens=$null;$errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($path,[ref]$tokens,[ref]$errors)
if($errors){throw $errors[0]}
$source=[IO.File]::ReadAllText($path)
$trap=$ast.Find({param($node)$node -is [Management.Automation.Language.TrapStatementAst]},$true)
$source=$source.Replace($trap.Extent.Text,'').Replace('[void]$script:window.ShowDialog()','').Replace('$PSScriptRoot',("'"+$appRoot.Replace("'","''")+"'"))
[void][IO.Directory]::CreateDirectory($TestRoot)
. ([scriptblock]::Create($source)) -VideoPath (Join-Path $appRoot 'assets\demo.mp4') -OutputDir $TestRoot -ClipRecExe (Join-Path $appRoot 'ClipRec.exe') -EditorConfigPath (Join-Path $TestRoot 'settings.json')
$script:checks=0
function Assert($condition,[string]$message){if(-not $condition){throw $message};$script:checks++}
try {
 $helper=[Windows.Interop.WindowInteropHelper]::new($script:window)
 Assert ($helper.Handle -eq [IntPtr]::Zero) 'Editor created an HWND before source initialization'
 $hwnd=$helper.EnsureHandle() # Owned hidden window only; never Show/activate.
 Assert (-not [ClipRecTaskbarReadback]::IsWindowVisible($hwnd)) 'Test window became visible'
 Assert ([Windows.Interop.HwndSource]::FromHwnd($hwnd).CompositionTarget.RenderMode -eq [Windows.Interop.RenderMode]::SoftwareOnly) 'Editor did not select software composition'
 Assert ($null -ne $script:taskbarIdentity) 'SourceInitialized did not bind taskbar identity'
 Assert ([ClipRecTaskbarReadback]::Read($hwnd,5) -eq 'ClipRec.Editor.v02') 'Missing explicit window AppID'
 Assert ([ClipRecTaskbarReadback]::Read($hwnd,3) -eq ((Join-Path $appRoot 'ClipRec.ico')+',0')) 'Taskbar group icon does not use ClipRec.ico'
 Assert ([ClipRecTaskbarReadback]::Read($hwnd,2) -eq ('"'+(Join-Path $appRoot 'ClipRec.exe')+'"')) 'Relaunch command targets the host instead of ClipRec'
 Assert ([ClipRecTaskbarReadback]::Read($hwnd,4) -eq 'ClipRec') 'Missing taskbar display name'
 Assert ($script:window.Icon.PixelWidth -eq 256) 'WPF window icon changed'
 # An export prevents closing and must retain the taskbar properties.
 $script:exportProcess=[object]::new()
 $script:window.Close()
 Assert ($null -ne $script:taskbarIdentity) 'Canceled close disposed identity'
 Assert ([ClipRecTaskbarReadback]::Read($hwnd,3) -eq ((Join-Path $appRoot 'ClipRec.ico')+',0')) 'Canceled close cleared taskbar icon'
 $script:exportProcess=$null
 $script:taskbarIdentity.Dispose();$script:taskbarIdentity.Dispose()
 foreach($id in 2,3,4,5){Assert ($null -eq [ClipRecTaskbarReadback]::Read($hwnd,$id)) 'Window property was not cleared'}
 $script:taskbarIdentity=$null
 Assert (-not [ClipRecTaskbarReadback]::IsWindowVisible($hwnd)) 'Test window became visible'
 Assert ($null -eq $script:waveProcess -and $null -eq $script:exportProcess) 'Test launched media work'
 Write-Output ('PASS: '+$script:checks+' hidden taskbar identity assertions; native Shell property readback, canceled close and disposal; no visible window/input.')
} finally {$script:exportProcess=$null;$script:window.Close()}
