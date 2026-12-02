param([Parameter(Mandatory=$true)][string]$FFmpeg,[Parameter(Mandatory=$true)][string]$ConfigPath)
$ErrorActionPreference='Stop'
Add-Type -AssemblyName PresentationFramework
$info=New-Object Diagnostics.ProcessStartInfo
$info.FileName=$FFmpeg;$info.Arguments='-hide_banner -list_devices true -f dshow -i dummy';$info.UseShellExecute=$false;$info.CreateNoWindow=$true;$info.RedirectStandardError=$true;$info.StandardErrorEncoding=[Text.Encoding]::UTF8
$proc=[Diagnostics.Process]::Start($info);$lines=$proc.StandardError.ReadToEnd();$proc.WaitForExit();$proc.Dispose()
$devices=@([regex]::Matches($lines,'"([^"\r\n]+)"\s+\(audio\)') | ForEach-Object {$_.Groups[1].Value} | Select-Object -Unique)
$current=@{mic='';micMode='off';system='';systemMode='loopback'}
if([IO.File]::Exists($ConfigPath)){
 try{
  $saved=Get-Content -Raw -Encoding UTF8 $ConfigPath|ConvertFrom-Json
  $current.mic=[string]$saved.mic;$current.system=[string]$saved.system
  $current.micMode=[string]$saved.micMode
  if(-not $current.micMode){$current.micMode=if($current.mic){'device'}else{'off'}}
  if($current.micMode -notin @('off','default','device')){throw '麦克风设置无效。'}
  $current.systemMode=[string]$saved.systemMode
  if(-not $current.systemMode){$current.systemMode=if($current.system){'device'}else{'off'}}
  if($current.systemMode -notin @('loopback','off','device')){throw '系统声音设置无效。'}
 }catch{[Windows.MessageBox]::Show('无法读取录音设置，请检查设置文件。','ClipRec')|Out-Null;return}
}
$x=@'
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml" Title="ClipRec · 录音设置" Width="520" Height="380" WindowStartupLocation="CenterScreen" Background="#101E31" Foreground="#EDF5FF" FontFamily="Microsoft YaHei UI" FontSize="13" ResizeMode="NoResize">
 <Grid Margin="20"><Grid.RowDefinitions><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="*"/><RowDefinition Height="Auto"/></Grid.RowDefinitions>
 <TextBlock Text="录音设备" FontSize="19" FontWeight="Bold"/><TextBlock Grid.Row="1" Text="麦克风" Margin="0,16,0,5"/><ComboBox x:Name="Mic" Grid.Row="2" Height="30"/>
 <StackPanel Grid.Row="3"><TextBlock Text="系统声音" TextWrapping="Wrap" Margin="0,14,0,5"/><ComboBox x:Name="System" Height="30"/></StackPanel>
 <TextBlock Grid.Row="4" Text="“系统播放声音”录制电脑当前播放的声音。选择“关闭”可不录制该来源。" Foreground="#AFC4DD" TextWrapping="Wrap" Margin="0,14,0,0"/>
 <StackPanel Grid.Row="5" Orientation="Horizontal" HorizontalAlignment="Right"><Button x:Name="Cancel" Content="取消" Width="90" Height="32" Margin="0,0,8,0"/><Button x:Name="Save" Content="保存" Width="90" Height="32"/></StackPanel>
 </Grid>
</Window>
'@
$w=[Windows.Markup.XamlReader]::Load((New-Object Xml.XmlNodeReader ([xml]$x)))
$mic=$w.FindName('Mic');$sys=$w.FindName('System')
function Add-AudioChoice($combo,[string]$label,[string]$mode,[string]$device='',[bool]$available=$true){
 $item=New-Object Windows.Controls.ComboBoxItem;$item.Content=$label
 $item.Tag=[pscustomobject]@{Mode=$mode;Device=$device;Available=$available};[void]$combo.Items.Add($item)
}
function Select-AudioChoice($combo,[string]$mode,[string]$device){
 foreach($item in $combo.Items){if($item.Tag.Mode -eq $mode -and ($mode -ne 'device' -or $item.Tag.Device -eq $device)){$combo.SelectedItem=$item;return}}
 Add-AudioChoice $combo $(if($device){$device}else{'原录音设备不可用'}) 'device' $device $false
 $combo.SelectedIndex=$combo.Items.Count-1
}
Add-AudioChoice $mic '关闭' 'off';Add-AudioChoice $mic '默认麦克风' 'default'
Add-AudioChoice $sys '系统播放声音（默认）' 'loopback';Add-AudioChoice $sys '关闭' 'off'
foreach($device in $devices){Add-AudioChoice $mic $device 'device' $device;Add-AudioChoice $sys $device 'device' $device}
Select-AudioChoice $mic $current.micMode $current.mic
Select-AudioChoice $sys $current.systemMode $current.system
$w.FindName('Cancel').Add_Click({$w.Close()})
$w.FindName('Save').Add_Click({
 $micChoice=$mic.SelectedItem.Tag;$systemChoice=$sys.SelectedItem.Tag
 $micMode=[string]$micChoice.Mode;$mode=[string]$systemChoice.Mode
 $m=if($micMode -eq 'device'){[string]$micChoice.Device}else{''};$s=if($mode -eq 'device'){[string]$systemChoice.Device}else{''}
 if(-not $micChoice.Available -or -not $systemChoice.Available){[Windows.MessageBox]::Show('原录音设备目前不可用，请重新选择设备或手动选择关闭。','ClipRec')|Out-Null;return}
 if($m -and $m -eq $s){[Windows.MessageBox]::Show('麦克风和系统声音不能选择同一个设备。','ClipRec')|Out-Null;return}
 [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($ConfigPath))|Out-Null
 [IO.File]::WriteAllText($ConfigPath,(@{mic=$m;micMode=$micMode;system=$s;systemMode=$mode}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false));$w.Close()
})
[void]$w.ShowDialog()
