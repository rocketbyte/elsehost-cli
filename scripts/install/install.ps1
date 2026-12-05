# Installs the offload CLI on Windows.
#
#   powershell -ExecutionPolicy Bypass -c "irm https://github.com/rocketbyte/offload-releases/releases/latest/download/install.ps1 | iex"
#
# Environment:
#   OFFLOAD_VERSION      Version to install, such as 0.20.0 (default: latest).
#   OFFLOAD_INSTALL_DIR  Where it's installed
#                        (default: %LOCALAPPDATA%\Programs\offload).
#
# The download is checked against the release's SHA256SUMS. The install
# folder is added to the user's PATH. Nothing needs administrator rights.

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$repository = 'rocketbyte/offload-releases'
$installDir = if ($env:OFFLOAD_INSTALL_DIR) { $env:OFFLOAD_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\offload' }

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { 'amd64' }
  'ARM64' { 'arm64' }
  default { throw "Unsupported processor: $env:PROCESSOR_ARCHITECTURE" }
}

$version = "$env:OFFLOAD_VERSION".TrimStart('v')
if (-not $version) {
  # The latest release redirects to its tag, which avoids the API's rate limit.
  $request = [Net.WebRequest]::Create("https://github.com/$repository/releases/latest")
  $request.AllowAutoRedirect = $false
  $response = $request.GetResponse()
  $location = $response.Headers['Location']
  $response.Close()
  if (-not $location -or $location -notmatch '/tag/v([^/]+)$') { throw 'Unable to find the latest release.' }
  $version = $Matches[1]
}

$bundle = "offload_windows_${arch}_v$version.tar.gz"
$base = "https://github.com/$repository/releases/download/v$version"
$work = Join-Path ([IO.Path]::GetTempPath()) ("offload-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
try {
  Write-Host "Downloading offload $version for windows/$arch..."
  Invoke-WebRequest -UseBasicParsing -Uri "$base/$bundle" -OutFile (Join-Path $work $bundle)
  Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile (Join-Path $work 'SHA256SUMS')

  $expected = (Get-Content (Join-Path $work 'SHA256SUMS') | Where-Object { $_ -match "^([0-9a-f]{64})\s+\*?$([regex]::Escape($bundle))$" } | ForEach-Object { $Matches[1] }) | Select-Object -First 1
  if (-not $expected) { throw "SHA256SUMS has no entry for $bundle." }
  $actual = (Get-FileHash -Algorithm SHA256 (Join-Path $work $bundle)).Hash.ToLowerInvariant()
  if ($actual -ne $expected) { throw "Checksum mismatch for $bundle." }

  $unpacked = Join-Path $work 'unpacked'
  New-Item -ItemType Directory -Path $unpacked | Out-Null
  tar -xzf (Join-Path $work $bundle) -C $unpacked
  if ($LASTEXITCODE -ne 0) { throw "Unable to unpack $bundle." }
  foreach ($file in 'offload.exe', 'offload-agents.tar.gz') {
    if (-not (Test-Path (Join-Path $unpacked $file))) { throw "$bundle is incomplete." }
  }

  # The daemon must be the CLI's version, and Windows can't replace a
  # running executable. Running projects' sessions are saved and resume.
  $existing = Join-Path $installDir 'offload.exe'
  $restart = $false
  if (Test-Path $existing) {
    & $existing daemon stop *> $null
    $restart = ($LASTEXITCODE -eq 0)
  }

  New-Item -ItemType Directory -Force -Path $installDir | Out-Null
  Copy-Item -Force (Join-Path $unpacked '*') $installDir
} finally {
  Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$entries = @($userPath -split ';' | Where-Object { $_ })
if ($entries -notcontains $installDir) {
  [Environment]::SetEnvironmentVariable('Path', (($entries + $installDir) -join ';'), 'User')
  Write-Host "Added $installDir to your PATH. Open a new terminal to use offload."
}
if ($restart) {
  & (Join-Path $installDir 'offload.exe') daemon start *> $null
  Write-Host 'Restarted the offload daemon; running projects reconnect on their own.'
}
Write-Host "Installed offload $version in $installDir."
