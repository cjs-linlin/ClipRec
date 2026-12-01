param(
  [Parameter(Mandatory=$true)][string]$ExePath,
  [string]$IconPath='',
  [string]$BaselineExePath=''
)
$ErrorActionPreference='Stop'
if(-not $IconPath){$IconPath=Join-Path (Split-Path $PSScriptRoot) 'ClipRec.ico'}
Add-Type -AssemblyName PresentationCore,WindowsBase
if(-not ('ClipRecIconResourceReader' -as [type])) {
  Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
public static class ClipRecIconResourceReader {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern IntPtr LoadLibraryEx(string name, IntPtr file, uint flags);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern IntPtr FindResource(IntPtr module, IntPtr name, IntPtr type);
    [DllImport("kernel32.dll", SetLastError=true)] static extern uint SizeofResource(IntPtr module, IntPtr resource);
    [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr LoadResource(IntPtr module, IntPtr resource);
    [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr LockResource(IntPtr resource);
    [DllImport("kernel32.dll")] static extern bool FreeLibrary(IntPtr module);
    public static byte[] Read(string path, int type, int name) {
        IntPtr module=LoadLibraryEx(path,IntPtr.Zero,0x22);
        if(module==IntPtr.Zero)throw new Win32Exception(Marshal.GetLastWin32Error());
        try {
            IntPtr resource=FindResource(module,(IntPtr)name,(IntPtr)type);
            if(resource==IntPtr.Zero)throw new Win32Exception(Marshal.GetLastWin32Error());
            int size=checked((int)SizeofResource(module,resource));
            IntPtr data=LockResource(LoadResource(module,resource));
            if(data==IntPtr.Zero || size<=0)throw new Win32Exception(Marshal.GetLastWin32Error());
            byte[] result=new byte[size];Marshal.Copy(data,result,0,size);return result;
        } finally {FreeLibrary(module);}
    }
}
'@
}
$ico=[IO.File]::ReadAllBytes($IconPath)
$reader=[IO.BinaryReader]::new([IO.MemoryStream]::new($ico))
$group=[ClipRecIconResourceReader]::Read([IO.Path]::GetFullPath($ExePath),14,1)
$groupReader=[IO.BinaryReader]::new([IO.MemoryStream]::new($group))
try {
  if($reader.ReadUInt16() -ne 0 -or $reader.ReadUInt16() -ne 1 -or $reader.ReadUInt16() -ne 7){throw 'ICO header/count mismatch'}
  if($groupReader.ReadUInt16() -ne 0 -or $groupReader.ReadUInt16() -ne 1 -or $groupReader.ReadUInt16() -ne 7 -or $group.Length -ne 104){throw 'Embedded icon group mismatch'}
  foreach($size in @(16,24,32,48,64,128,256)){
    $entry=$reader.ReadBytes(8);$length=$reader.ReadUInt32();$offset=$reader.ReadUInt32()
    $dimension=if($entry[0] -eq 0){256}else{[int]$entry[0]}
    if($dimension -ne $size -or $entry[0] -ne $entry[1]){throw 'ICO sizes/order mismatch'}
    if([Convert]::ToBase64String($entry) -ne [Convert]::ToBase64String($groupReader.ReadBytes(8)) -or $length -ne $groupReader.ReadUInt32()){throw 'Group directory entry mismatch'}
    $id=$groupReader.ReadUInt16();$image=[ClipRecIconResourceReader]::Read([IO.Path]::GetFullPath($ExePath),3,$id)
    $expected=New-Object byte[] $length;[Buffer]::BlockCopy($ico,[int]$offset,$expected,0,[int]$length)
    if([Convert]::ToBase64String($expected) -ne [Convert]::ToBase64String($image)){throw 'Embedded icon image mismatch'}
  }
}finally{$reader.Dispose();$groupReader.Dispose()}
$stream=[IO.File]::OpenRead($IconPath)
try{$decoder=[Windows.Media.Imaging.IconBitmapDecoder]::new($stream,[Windows.Media.Imaging.BitmapCreateOptions]::PreservePixelFormat,[Windows.Media.Imaging.BitmapCacheOption]::OnLoad)}finally{$stream.Dispose()}
if($decoder.Frames.Count -ne 7 -or ($decoder.Frames | Sort-Object PixelWidth -Descending | Select-Object -First 1).PixelWidth -ne 256){throw 'WPF icon decode mismatch'}
function Read-PeSections([string]$path) {
  $bytes=[IO.File]::ReadAllBytes($path);$r=[IO.BinaryReader]::new([IO.MemoryStream]::new($bytes))
  try {
    $r.BaseStream.Position=60;$pe=$r.ReadInt32();$r.BaseStream.Position=$pe
    if($r.ReadUInt32() -ne 0x4550){throw 'Invalid PE signature'}
    $machine=$r.ReadUInt16();$count=$r.ReadUInt16();$r.BaseStream.Position=$pe+12;$symbols=$r.ReadUInt32();$r.BaseStream.Position=$pe+20;$optionalSize=$r.ReadUInt16()
    $r.BaseStream.Position=$pe+24+16;$entry=$r.ReadUInt32();$r.BaseStream.Position=$pe+24+24;$imageBase=$r.ReadUInt64()
    $r.BaseStream.Position=$pe+24+68;$subsystem=$r.ReadUInt16();$sections=@{}
    $r.BaseStream.Position=$pe+24+112+5*8;$relocations=$r.ReadUInt32()
    for($i=0;$i -lt $count;$i++){
      $r.BaseStream.Position=$pe+24+$optionalSize+40*$i
      $name=[Text.Encoding]::ASCII.GetString($r.ReadBytes(8)).TrimEnd([char]0)
      $virtualSize=$r.ReadUInt32();$rva=$r.ReadUInt32();$rawSize=$r.ReadUInt32();$offset=$r.ReadUInt32()
      if($rawSize -eq 0){$sections[$name]=@{rva=$rva;offset=$offset;hash='empty'};continue}
      $sha=[Security.Cryptography.SHA256]::Create();try{$hash=[BitConverter]::ToString($sha.ComputeHash($bytes,[int]$offset,[int]$rawSize))}finally{$sha.Dispose()}
      $sections[$name]=@{rva=$rva;offset=$offset;hash=$hash}
    }
    return @{machine=$machine;entry=$entry;imageBase=$imageBase;subsystem=$subsystem;sections=$sections;symbols=$symbols;relocations=$relocations}
  }finally{$r.Dispose()}
}
if($BaselineExePath){
  $before=Read-PeSections $BaselineExePath;$after=Read-PeSections $ExePath
  foreach($name in @('machine','entry','imageBase','subsystem')){if($before[$name] -ne $after[$name]){throw ('PE entry metadata changed: '+$name)}}
  foreach($name in $before.sections.Keys){
    if($name -eq '.rsrc'){continue}
    if($before.sections[$name].hash -ne $after.sections[$name].hash){throw ('Non-resource section bytes changed: '+$name)}
    if($name -notin @('.reloc','.symtab') -and $before.sections[$name].rva -ne $after.sections[$name].rva){throw ('Code/data section RVA changed: '+$name)}
  }
  if($after.relocations -ne $after.sections['.reloc'].rva){throw 'Relocation directory does not point to relocated section'}
  if($after.symbols -ne $after.sections['.symtab'].offset){throw 'COFF symbol pointer does not point to relocated symbol table'}
}
Write-Output 'PASS: 7 ICO sizes/order and WPF decode; all RT_ICON bytes match ICO; RT_GROUP_ICON valid; original section bytes/code RVAs/entry unchanged and relocation/symbol pointers valid when baseline supplied. No EXE entry point or desktop window started.'
