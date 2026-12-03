# FEDERaiDE-Lite Windows Installer
$ErrorActionPreference = "Stop"

$repo = "ROCK-LAB-PRIVATE-LIMITED/federaide-lite"
$asset = "fedlite.exe"
$url = "https://github.com/$repo/releases/latest/download/$asset"

# 1. Target directory inside user LocalAppData
$installDir = Join-Path $env:LOCALAPPDATA "fedlite"
if (-not (Test-Path $installDir)) {
    New-Item -ItemType Directory -Path $installDir -Force | Out-Null
}

$destPath = Join-Path $installDir "fedlite.exe"
$tmpPath  = Join-Path $installDir "fedlite.exe.tmp"

Write-Host "[*] Downloading fedlite for Windows (amd64)..." -ForegroundColor Cyan
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls13

Invoke-WebRequest -Uri $url -OutFile $tmpPath -UseBasicParsing
Move-Item -Path $tmpPath -Destination $destPath -Force

# 2. Add to User Environment PATH permanently if not present
$userPath = [Environment]::GetEnvironmentVariable("Path", [EnvironmentVariableTarget]::User)
$pathParts = $userPath -split ';' | Where-Object { $_ -ne "" }

if ($pathParts -notcontains $installDir) {
    Write-Host "[*] Adding $installDir to User PATH..." -ForegroundColor Yellow
    $newPath = ($pathParts + $installDir) -join ';'
    [Environment]::SetEnvironmentVariable("Path", $newPath, [EnvironmentVariableTarget]::User)
}

# 3. Inject directly into current session so 'fedlite' works IMMEDIATELY
$sessionParts = $env:Path -split ';' | Where-Object { $_ -ne "" }
if ($sessionParts -notcontains $installDir) {
    $env:Path = "$installDir;$env:Path"
}

Write-Host "[+] Successfully installed fedlite to: $destPath" -ForegroundColor Green
Write-Host "[+] You can now run fedlite immediately by typing: fedlite" -ForegroundColor Green