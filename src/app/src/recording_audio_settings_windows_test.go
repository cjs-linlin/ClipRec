//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordingAudioSettingsTypedRoundTripSTA(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("..", "AudioSettings.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := `$ErrorActionPreference='Stop'
Add-Type -AssemblyName PresentationFramework
$source=[IO.File]::ReadAllText('` + strings.ReplaceAll(path, "'", "''") + `')
$parseTokens=$null;$parseErrors=$null
[Management.Automation.Language.Parser]::ParseInput($source,[ref]$parseTokens,[ref]$parseErrors)|Out-Null
if($parseErrors.Count){throw $parseErrors[0]}
$body=$source.Substring($source.IndexOf('$x=@')) -replace '\[void\]\$w\.ShowDialog\(\)',''
$devices=@('默认麦克风','关闭','Legacy Mic')
$cases=@(
 @{mic='stale';micMode='default';system='';systemMode='loopback';expected='default';expectedMic=''},
 @{mic='stale';micMode='off';system='';systemMode='off';expected='off';expectedMic=''},
 @{mic='默认麦克风';micMode='device';system='';systemMode='loopback';expected='device';expectedMic='默认麦克风'},
 @{mic='关闭';micMode='device';system='';systemMode='loopback';expected='device';expectedMic='关闭'}
)
$count=0
foreach($case in $cases){
 $current=$case;$ConfigPath=Join-Path '` + strings.ReplaceAll(dir, "'", "''") + `' ($count.ToString()+'.json')
 Invoke-Expression $body
 if($w.Width -ne 520 -or $w.Height -ne 380 -or $w.IsVisible){throw 'settings window shape/visibility changed'}
 if($mic.SelectedItem.Tag.Mode -ne $case.expected){throw 'typed selection mismatch'}
 if($mic.Items.Count -ne 5 -or $sys.Items.Count -ne 5){throw 'choice structure changed'}
 $w.FindName('Save').RaiseEvent([Windows.RoutedEventArgs]::new([Windows.Controls.Button]::ClickEvent))
 $saved=Get-Content -Raw -Encoding UTF8 $ConfigPath|ConvertFrom-Json
 if($saved.micMode -ne $case.expected -or $saved.mic -ne $case.expectedMic -or $saved.systemMode -ne $case.systemMode){throw 'settings round trip changed mode/device'}
 $count++
}
$current=@{mic='Missing';micMode='device';system='';systemMode='off'}
$ConfigPath=Join-Path '` + strings.ReplaceAll(dir, "'", "''") + `' 'cancel.json'
[IO.File]::WriteAllText($ConfigPath,'unchanged')
Invoke-Expression $body
if($mic.SelectedItem.Tag.Available -or $mic.SelectedItem.Tag.Device -ne 'Missing'){throw 'missing device was silently closed'}
$w.FindName('Cancel').RaiseEvent([Windows.RoutedEventArgs]::new([Windows.Controls.Button]::ClickEvent))
if([IO.File]::ReadAllText($ConfigPath) -ne 'unchanged'){throw 'Cancel wrote configuration'}
'STA settings typed choices and 4 round trips plus cancel passed'
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-NonInteractive", "-Command", script)
	hideCommandWindow(cmd)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("STA settings round trip: %v\n%s", err, output)
	}
	t.Log(strings.TrimSpace(string(output)))
}
