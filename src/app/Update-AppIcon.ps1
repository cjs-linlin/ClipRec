param(
  [Parameter(Mandatory=$true)][string]$ExePath,
  [string]$IconPath = ''
)
$ErrorActionPreference='Stop'
if(-not $IconPath){$IconPath=Join-Path $PSScriptRoot 'ClipRec.ico'}
if(-not ('ClipRecIconResourceWriter' -as [type])) {
  Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.ComponentModel;
using System.Runtime.InteropServices;
public static class ClipRecIconResourceWriter {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern IntPtr BeginUpdateResource(string path, bool deleteExisting);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern bool UpdateResource(IntPtr update, IntPtr type, IntPtr name, ushort language, byte[] bytes, uint size);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern bool EndUpdateResource(IntPtr update, bool discard);
    static uint SymbolSection(string path, out long field, out uint pointer) {
        using(var reader=new BinaryReader(File.OpenRead(path))) {
            reader.BaseStream.Position=60;int pe=reader.ReadInt32();
            reader.BaseStream.Position=pe;
            if(reader.ReadUInt32()!=0x4550)throw new InvalidDataException("Invalid PE signature.");
            reader.BaseStream.Position=pe+6;ushort count=reader.ReadUInt16();
            field=pe+12;reader.BaseStream.Position=field;pointer=reader.ReadUInt32();
            reader.BaseStream.Position=pe+20;ushort optional=reader.ReadUInt16();
            for(int i=0;i<count;i++) {
                reader.BaseStream.Position=pe+24+optional+40*i;
                string name=System.Text.Encoding.ASCII.GetString(reader.ReadBytes(8)).TrimEnd('\0');
                if(name==".symtab") {
                    reader.BaseStream.Position+=12;return reader.ReadUInt32();
                }
            }
            return 0;
        }
    }
    public static void Apply(string exePath, string iconPath) {
        long symbolField;uint originalSymbols;
        uint originalSymbolSection=SymbolSection(exePath,out symbolField,out originalSymbols);
        if(originalSymbols!=0 && (originalSymbolSection==0 || originalSymbols<originalSymbolSection))
            throw new InvalidDataException("Unsupported COFF symbol table placement.");
        byte[] icon=File.ReadAllBytes(iconPath);
        using(var reader=new BinaryReader(new MemoryStream(icon))) {
            if(icon.Length<6 || reader.ReadUInt16()!=0 || reader.ReadUInt16()!=1)
                throw new InvalidDataException("Invalid ICO header.");
            ushort count=reader.ReadUInt16();
            if(count==0 || count>256 || icon.Length<6+16*count)
                throw new InvalidDataException("Invalid ICO image count.");
            byte[][] images=new byte[count][];
            byte[] group;
            using(var stream=new MemoryStream()) {
                using(var writer=new BinaryWriter(stream)) {
                    writer.Write((ushort)0);writer.Write((ushort)1);writer.Write(count);
                    for(int i=0;i<count;i++) {
                        writer.Write(reader.ReadBytes(8));
                        uint length=reader.ReadUInt32(), offset=reader.ReadUInt32();
                        if(length==0 || offset<6+16*count || (ulong)offset+length>(ulong)icon.Length)
                            throw new InvalidDataException("Invalid ICO image bounds.");
                        images[i]=new byte[checked((int)length)];
                        Buffer.BlockCopy(icon,checked((int)offset),images[i],0,images[i].Length);
                        writer.Write(length);writer.Write((ushort)(i+1));
                    }
                    group=stream.ToArray();
                }
            }
            IntPtr update=BeginUpdateResource(exePath,false);
            if(update==IntPtr.Zero)throw new Win32Exception(Marshal.GetLastWin32Error());
            bool ended=false;
            try {
                for(int i=0;i<count;i++)
                    if(!UpdateResource(update,(IntPtr)3,(IntPtr)(i+1),0,images[i],(uint)images[i].Length))
                        throw new Win32Exception(Marshal.GetLastWin32Error());
                if(!UpdateResource(update,(IntPtr)14,(IntPtr)1,0,group,(uint)group.Length))
                    throw new Win32Exception(Marshal.GetLastWin32Error());
                ended=true;
                if(!EndUpdateResource(update,false))throw new Win32Exception(Marshal.GetLastWin32Error());
            } finally {if(!ended)EndUpdateResource(update,true);}
        }
        // UpdateResource moves Go's .symtab but leaves its COFF file pointer stale.
        if(originalSymbols!=0) {
            uint currentSymbols;
            uint currentSection=SymbolSection(exePath,out symbolField,out currentSymbols);
            if(currentSection==0)throw new InvalidDataException("COFF symbol section was lost.");
            uint expected=checked(currentSection+(originalSymbols-originalSymbolSection));
            using(var writer=new BinaryWriter(File.Open(exePath,FileMode.Open,FileAccess.Write))) {
                writer.BaseStream.Position=symbolField;writer.Write(expected);
            }
        }
    }
}
'@
}
$exe=[IO.Path]::GetFullPath($ExePath)
$icon=[IO.Path]::GetFullPath($IconPath)
if(-not [IO.File]::Exists($exe) -or -not [IO.File]::Exists($icon)){throw 'Executable or icon file does not exist.'}
$temporary=Join-Path ([IO.Path]::GetDirectoryName($exe)) ([IO.Path]::GetRandomFileName()+'.exe')
try {
  [IO.File]::Copy($exe,$temporary,$false)
  [ClipRecIconResourceWriter]::Apply($temporary,$icon)
  [IO.File]::Copy($temporary,$exe,$true)
} finally {if([IO.File]::Exists($temporary)){[IO.File]::Delete($temporary)}}
Write-Output ('Embedded application icon: '+$exe)
