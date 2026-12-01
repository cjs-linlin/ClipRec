param([Parameter(Mandatory=$true)][string]$FFmpeg,[Parameter(Mandatory=$true)][string]$ConfigPath)
$ErrorActionPreference='Stop'
Add-Type -AssemblyName PresentationFramework
$info=New-Object Diagnostics.ProcessStartInfo
$info.FileName=$FFmpeg;$info.Arguments='-hide_banner -list_devices true -f dshow -i dummy';$info.UseShellExecute=$false;$info.CreateNoWindow=$true;$info.RedirectStandardError=$true;$info.StandardErrorEncoding=[Text.Encoding]::UTF8
$proc=[Diagnostics.Process]::Start($info);$lines=$proc.StandardError.ReadToEnd();$proc.WaitForExit();$proc.Dispose()
$devices=@([regex]::Matches($lines,'"([^"\r\n]+)"\s+\(audio\)') | ForEach-Object {$_.Groups[1].Value} | Select-Object -Unique)
$current=@{mic='';system=''}
if([IO.File]::Exists($ConfigPath)){try{$saved=Get-Content -Raw -Encoding UTF8 $ConfigPath|ConvertFrom-Json;$current.mic=[string]$saved.mic;$current.system=[string]$saved.system}catch{}}
$x=@'
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml" Title="ClipRec · 录音设置" Width="520" Height="380" WindowStartupLocation="CenterScreen" Background="#101E31" Foreground="#EDF5FF" FontFamily="Microsoft YaHei UI" FontSize="13" ResizeMode="NoResize">
 <Grid Margin="20"><Grid.RowDefinitions><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="Auto"/><RowDefinition Height="*"/><RowDefinition Height="Auto"/></Grid.RowDefinitions>
 <TextBlock Text="录音设备" FontSize="19" FontWeight="Bold"/><TextBlock Grid.Row="1" Text="麦克风" Margin="0,16,0,5"/><ComboBox x:Name="Mic" Grid.Row="2" Height="30"/>
 <StackPanel Grid.Row="3"><TextBlock Text="系统声音（需要立体声混音或虚拟音频输入设备）" TextWrapping="Wrap" Margin="0,14,0,5"/><ComboBox x:Name="System" Height="30"/></StackPanel>
 <TextBlock Grid.Row="4" Text="选择“关闭”可不录制该来源。系统声音需要 Windows 中已有可用的环回输入设备。" Foreground="#AFC4DD" TextWrapping="Wrap" Margin="0,14,0,0"/>
 <StackPanel Grid.Row="5" Orientation="Horizontal" HorizontalAlignment="Right"><Button x:Name="Cancel" Content="取消" Width="90" Height="32" Margin="0,0,8,0"/><Button x:Name="Save" Content="保存" Width="90" Height="32"/></StackPanel>
 </Grid>
</Window>
'@
$w=[Windows.Markup.XamlReader]::Load((New-Object Xml.XmlNodeReader ([xml]$x)))
$mic=$w.FindName('Mic');$sys=$w.FindName('System')
foreach($combo in @($mic,$sys)){[void]$combo.Items.Add('关闭');foreach($device in $devices){[void]$combo.Items.Add($device)};$combo.SelectedIndex=0}
if($current.mic -and $devices -contains $current.mic){$mic.SelectedItem=$current.mic}
if($current.system -and $devices -contains $current.system){$sys.SelectedItem=$current.system}
$w.FindName('Cancel').Add_Click({$w.Close()})
$w.FindName('Save').Add_Click({
 $m=if($mic.SelectedIndex -gt 0){[string]$mic.SelectedItem}else{''};$s=if($sys.SelectedIndex -gt 0){[string]$sys.SelectedItem}else{''}
 if($m -and $m -eq $s){[Windows.MessageBox]::Show('麦克风和系统声音不能选择同一个设备。','ClipRec')|Out-Null;return}
 [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($ConfigPath))|Out-Null
 [IO.File]::WriteAllText($ConfigPath,(@{mic=$m;system=$s}|ConvertTo-Json -Compress),[Text.UTF8Encoding]::new($false));$w.Close()
})
[void]$w.ShowDialog()
