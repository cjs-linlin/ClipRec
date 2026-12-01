function Read-JsonArray([string]$json) {
  @((ConvertFrom-Json -InputObject $json) | ForEach-Object { $_ })
}
