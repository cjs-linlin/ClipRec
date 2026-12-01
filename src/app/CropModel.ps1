function Get-VideoDisplayRect([double]$surfaceWidth,[double]$surfaceHeight,[double]$videoWidth,[double]$videoHeight) {
  if($surfaceWidth -le 0 -or $surfaceHeight -le 0 -or $videoWidth -le 0 -or $videoHeight -le 0){return $null}
  $scale=[Math]::Min($surfaceWidth/$videoWidth,$surfaceHeight/$videoHeight)
  $w=$videoWidth*$scale;$h=$videoHeight*$scale
  return @{X=($surfaceWidth-$w)/2;Y=($surfaceHeight-$h)/2;W=$w;H=$h}
}
function New-CropForRatio([double]$ratio,[double]$videoWidth,[double]$videoHeight) {
  if($ratio -le 0){return @{x=0.0;y=0.0;w=1.0;h=1.0}}
  $w=$videoWidth;$h=$w/$ratio
  if($h -gt $videoHeight){$h=$videoHeight;$w=$h*$ratio}
  $nw=$w/$videoWidth;$nh=$h/$videoHeight
  return @{x=(1.0-$nw)/2;y=(1.0-$nh)/2;w=$nw;h=$nh}
}
function Move-Crop($crop,[double]$dx,[double]$dy) {
  return @{x=[Math]::Max(0.0,[Math]::Min(1.0-$crop.w,$crop.x+$dx));y=[Math]::Max(0.0,[Math]::Min(1.0-$crop.h,$crop.y+$dy));w=[double]$crop.w;h=[double]$crop.h}
}
function Resize-Crop($crop,[double]$dx,[double]$dy,[double]$ratio,[double]$videoWidth,[double]$videoHeight) {
  $minW=[Math]::Min(1.0-$crop.x,16.0/$videoWidth);$minH=[Math]::Min(1.0-$crop.y,16.0/$videoHeight)
  if($ratio -gt 0){
    $factor=$videoWidth/($videoHeight*$ratio)
    $dw=$dx;if([Math]::Abs($dy/$factor) -gt [Math]::Abs($dx)){$dw=$dy/$factor}
    $low=[Math]::Max($minW,$minH/$factor);$high=[Math]::Min(1.0-$crop.x,(1.0-$crop.y)/$factor)
    $w=[Math]::Max($low,[Math]::Min($high,$crop.w+$dw));$h=$w*$factor
  }else{$w=[Math]::Max($minW,[Math]::Min(1.0-$crop.x,$crop.w+$dx));$h=[Math]::Max($minH,[Math]::Min(1.0-$crop.y,$crop.h+$dy))}
  return @{x=[double]$crop.x;y=[double]$crop.y;w=$w;h=$h}
}
function Resize-CropEdge($crop,[string]$edge,[double]$dx,[double]$dy,[double]$ratio,[double]$videoWidth,[double]$videoHeight) {
  $x=[double]$crop.x;$y=[double]$crop.y;$w=[double]$crop.w;$h=[double]$crop.h
  $minW=[Math]::Min(1.0,16.0/$videoWidth);$minH=[Math]::Min(1.0,16.0/$videoHeight)
  if($edge -eq 'left' -or $edge -eq 'right'){
    $anchor=if($edge -eq 'left'){$x+$w}else{$x};$desired=if($edge -eq 'left'){$w-$dx}else{$w+$dx}
    $max=if($edge -eq 'left'){$anchor}else{1.0-$anchor}
    if($ratio -gt 0){$factor=$videoWidth/($videoHeight*$ratio);$center=$y+$h/2;$max=[Math]::Min($max,2.0*[Math]::Min($center,1.0-$center)/$factor);$minW=[Math]::Max($minW,$minH/$factor)}
    $w=[Math]::Max([Math]::Min($minW,$max),[Math]::Min($max,$desired))
    if($edge -eq 'left'){$x=$anchor-$w}
    if($ratio -gt 0){$h=$w*$factor;$y=$center-$h/2}
  }else{
    $anchor=if($edge -eq 'top'){$y+$h}else{$y};$desired=if($edge -eq 'top'){$h-$dy}else{$h+$dy}
    $max=if($edge -eq 'top'){$anchor}else{1.0-$anchor}
    if($ratio -gt 0){$factor=$videoWidth/($videoHeight*$ratio);$center=$x+$w/2;$max=[Math]::Min($max,2.0*[Math]::Min($center,1.0-$center)*$factor);$minH=[Math]::Max($minH,$minW*$factor)}
    $h=[Math]::Max([Math]::Min($minH,$max),[Math]::Min($max,$desired))
    if($edge -eq 'top'){$y=$anchor-$h}
    if($ratio -gt 0){$w=$h/$factor;$x=$center-$w/2}
  }
  return @{x=$x;y=$y;w=$w;h=$h}
}
function Get-CropPreviewTransform($crop,$display,[double]$surfaceWidth,[double]$surfaceHeight) {
  $scale=[Math]::Min($surfaceWidth/($display.W*$crop.w),$surfaceHeight/($display.H*$crop.h))
  $tx=($surfaceWidth-$display.W*$crop.w*$scale)/2.0-($display.X+$crop.x*$display.W)*$scale
  $ty=($surfaceHeight-$display.H*$crop.h*$scale)/2.0-($display.Y+$crop.y*$display.H)*$scale
  return @{Scale=$scale;X=$tx;Y=$ty;ClipX=($display.X+$crop.x*$display.W);ClipY=($display.Y+$crop.y*$display.H);ClipW=($display.W*$crop.w);ClipH=($display.H*$crop.h)}
}
