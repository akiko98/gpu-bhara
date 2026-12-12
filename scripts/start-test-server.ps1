# Runs the GPU Bhara test control server on your own Windows PC, reachable
# from the internet through bore.pub, a free public TCP tunnel. Good for a
# short trial: the server only works while this PC is on and this window is
# open.
#
# Start it from PowerShell with one line:
#
#   irm https://raw.githubusercontent.com/akiko98/gpu-bhara/main/scripts/start-test-server.ps1 | iex
#
# Everything is kept in %USERPROFILE%\GPUBhara-Server. Running it again keeps
# the same address and data, so the host's app keeps working.

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Release = 'https://github.com/akiko98/gpu-bhara/releases/latest/download'
$Dir = Join-Path $env:USERPROFILE 'GPUBhara-Server'
$Data = Join-Path $Dir 'data'
$LocalPort = 8443
New-Item -ItemType Directory -Force -Path $Data | Out-Null

function Say($m) { Write-Host "`n==> $m" -ForegroundColor Green }

Say 'Downloading the server and the host app'
Invoke-WebRequest "$Release/gpubhara-server-windows-amd64.exe" -OutFile (Join-Path $Dir 'gpubhara-server.exe') -UseBasicParsing
Invoke-WebRequest "$Release/GPUBhara-Host.zip" -OutFile (Join-Path $Data 'GPUBhara-Host.zip') -UseBasicParsing
$Server = Join-Path $Dir 'gpubhara-server.exe'

$Bore = Join-Path $Dir 'bore.exe'
if (-not (Test-Path $Bore)) {
    Say 'Downloading bore (the free tunnel)'
    $url = 'https://github.com/ekzhang/bore/releases/download/v0.6.0/bore-v0.6.0-x86_64-pc-windows-msvc.zip'
    try {
        $rel = Invoke-RestMethod 'https://api.github.com/repos/ekzhang/bore/releases/latest' -UseBasicParsing
        $asset = $rel.assets | Where-Object { $_.name -like '*x86_64-pc-windows-msvc.zip' } | Select-Object -First 1
        if ($asset) { $url = $asset.browser_download_url }
    } catch { }
    $zip = Join-Path $Dir 'bore.zip'
    Invoke-WebRequest $url -OutFile $zip -UseBasicParsing
    Expand-Archive $zip -DestinationPath (Join-Path $Dir 'bore-tmp') -Force
    Get-ChildItem (Join-Path $Dir 'bore-tmp') -Recurse -Filter 'bore.exe' | Select-Object -First 1 | Move-Item -Destination $Bore -Force
    Remove-Item $zip, (Join-Path $Dir 'bore-tmp') -Recurse -Force
}

$TokenFile = Join-Path $Dir 'ADMIN-PASSWORD.txt'
if (-not (Test-Path $TokenFile)) {
    Say 'Creating the admin password'
    $out = & $Server -data $Data -reset-admin-token
    ($out -split ' ')[-1].Trim() | Set-Content $TokenFile
}
$Token = (Get-Content $TokenFile).Trim()

# Keep the same public port between runs, so the host's settings stay valid.
$PortFile = Join-Path $Dir 'public-port.txt'
function Start-Tunnel($port) {
    $log = Join-Path $Dir 'bore.log'
    $p = Start-Process -FilePath $Bore -ArgumentList "local $LocalPort --to bore.pub --port $port" `
        -PassThru -WindowStyle Hidden -RedirectStandardOutput $log -RedirectStandardError (Join-Path $Dir 'bore-err.log')
    Start-Sleep -Seconds 4
    if ($p.HasExited) { return $null }
    return $p
}
$newPort = $false
if (Test-Path $PortFile) { $Port = [int](Get-Content $PortFile) } else { $Port = Get-Random -Minimum 20000 -Maximum 60000; $newPort = $true }
Say "Opening the tunnel at bore.pub:$Port"
$Tunnel = Start-Tunnel $Port
if (-not $Tunnel) {
    Write-Host "Port $Port is taken on bore.pub, trying another one." -ForegroundColor Yellow
    $Port = Get-Random -Minimum 20000 -Maximum 60000; $newPort = $true
    $Tunnel = Start-Tunnel $Port
    if (-not $Tunnel) { throw "Could not open the tunnel. See $Dir\bore-err.log" }
}
Set-Content $PortFile $Port

Write-Host ''
Write-Host '================================================================' -ForegroundColor Cyan
Write-Host '  GPU Bhara test server is starting. KEEP THIS WINDOW OPEN.'
Write-Host ''
Write-Host '  1. Open the admin page:  https://localhost:8443/admin'
Write-Host '     Your browser will warn that the connection is not private.'
Write-Host '     That is expected: click "Advanced", then "Continue".'
Write-Host "  2. Admin password:       $Token"
Write-Host '  3. Press "Download GPUBhara-Host.zip" and send it to your host.'
if ($newPort) {
    Write-Host ''
    Write-Host "  The public address is new (bore.pub:$Port): send the host a" -ForegroundColor Yellow
    Write-Host '  fresh zip from the admin page.' -ForegroundColor Yellow
}
Write-Host ''
Write-Host '  Stop the server: close this window (or press Ctrl+C).'
Write-Host '  Keep this PC from sleeping while your host is testing.'
Write-Host '================================================================' -ForegroundColor Cyan
Write-Host ''

try {
    # Listen only on this PC; the tunnel brings the host's connections here.
    & $Server -data $Data -addr "127.0.0.1:$LocalPort" -public-host bore.pub -public-port $Port -dev-otp
} finally {
    if ($Tunnel -and -not $Tunnel.HasExited) { Stop-Process -Id $Tunnel.Id -Force }
}
