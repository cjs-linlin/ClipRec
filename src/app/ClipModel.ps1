function Get-ClipParts($clip) {
  if($null -ne $clip.PSObject.Properties['Parts'] -and $null -ne $clip.Parts){foreach($p in $clip.Parts){$p}}
  else {$clip}
}
function Get-ClipDuration($clip) {
  $sum=0.0;foreach($p in (Get-ClipParts $clip)){$sum += [double]$p.End-[double]$p.Start};return $sum
}
function New-ClipFromParts($parts) {
  $items=@($parts);if($items.Count -eq 0){throw '片段不能为空'}
  $copy=@(foreach($p in $items){[pscustomobject]@{Start=[double]$p.Start;End=[double]$p.End}})
  return [pscustomobject]@{Start=[double]$copy[0].Start;End=[double]$copy[-1].End;Parts=$copy}
}
function Slice-Clip($clip,[double]$start,[double]$end) {
  $pos=0.0;$out=@()
  foreach($p in (Get-ClipParts $clip)){
    $length=[double]$p.End-[double]$p.Start
    $a=[Math]::Max($start,$pos);$b=[Math]::Min($end,$pos+$length)
    if($b-$a -gt 0.000001){
      if($b-$a -lt 0.08){throw '裁剪位置离原片段边界太近，请至少保留 0.08 秒。'}
      $out += [pscustomobject]@{Start=([double]$p.Start+$a-$pos);End=([double]$p.Start+$b-$pos)}
    }
    $pos += $length
  }
  if($out.Count -eq 0){throw '裁剪后片段为空'}
  return New-ClipFromParts $out
}
