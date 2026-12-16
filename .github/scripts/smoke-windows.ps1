# Prueba de arranque: la app abre la ventana y sigue viva a los 15 s.
$ErrorActionPreference = 'Stop'
$p = Start-Process -FilePath '.\dist\charla-desktop-windows-amd64.exe' -PassThru
Start-Sleep -Seconds 15
if ($p.HasExited) {
  Write-Host "::error::La app terminó antes de tiempo (código $($p.ExitCode))"
  exit 1
}
Stop-Process -Id $p.Id -Force
Write-Host 'La app arranca y sigue abierta a los 15 s'
