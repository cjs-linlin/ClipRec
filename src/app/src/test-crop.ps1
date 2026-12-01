$ErrorActionPreference='Stop'
. (Join-Path (Split-Path $PSScriptRoot) 'CropModel.ps1')
$r=Get-VideoDisplayRect 1000 500 1920 1080
if([Math]::Abs($r.X-55.5556) -gt 0.01 -or $r.Y -ne 0 -or $r.H -ne 500){throw 'Letterbox mapping failed'}
$c=New-CropForRatio (9.0/16.0) 1920 1080
if([Math]::Abs(($c.w*1920)/($c.h*1080)-9.0/16.0) -gt 0.00001){throw '9:16 ratio failed'}
$m=Move-Crop $c -9 9
if($m.x -ne 0 -or $m.y+$m.h -gt 1.000001){throw 'Crop move out of bounds'}
$s=Resize-Crop $c -0.05 -0.05 (9.0/16.0) 1920 1080
if($s.w -ge $c.w -or $s.h -ge $c.h -or [Math]::Abs(($s.w*1920)/($s.h*1080)-9.0/16.0) -gt 0.00001){throw 'Crop resize failed'}
foreach($edge in @('left','right','top','bottom')) {
 $start=New-CropForRatio (9.0/16.0) 1920 1080
 $dx=if($edge -eq 'left'){0.02}elseif($edge -eq 'right'){-0.02}else{0.0}
 $dy=if($edge -eq 'top'){0.04}elseif($edge -eq 'bottom'){-0.04}else{0.0}
 $e=Resize-CropEdge $start $edge $dx $dy (9.0/16.0) 1920 1080
 if($e.w -ge $start.w -or $e.h -ge $start.h -or $e.x -lt 0 -or $e.y -lt 0 -or $e.x+$e.w -gt 1.000001 -or $e.y+$e.h -gt 1.000001 -or [Math]::Abs(($e.w*1920)/($e.h*1080)-9.0/16.0) -gt 0.00001){throw "Edge $edge resize failed"}
}
$t=Get-CropPreviewTransform $c $r 1000 500
if($t.Scale -le 0 -or [Math]::Abs($t.ClipW/$t.ClipH-9.0/16.0) -gt 0.00001 -or [Math]::Abs(($t.ClipX*$t.Scale+$t.X)-((1000-$t.ClipW*$t.Scale)/2)) -gt 0.00001){throw 'Preview mapping failed'}
'Crop mapping and ratio passed'
