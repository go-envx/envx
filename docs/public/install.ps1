# Installs envx on Windows from its GitHub Releases:
#
#   irm https://go-envx.github.io/envx/install.ps1 | iex
#
# Pass a version to install that release instead of the latest:
#
#   & ([scriptblock]::Create((irm https://go-envx.github.io/envx/install.ps1))) -Version 2.0.1
#
# Environment variables (used when the matching parameter isn't given):
#   ENVX_VERSION      Version to install (default: latest)
#   ENVX_INSTALL_DIR  Directory to install envx into (default: %LOCALAPPDATA%\Programs\envx)
#   ENVX_DOWNLOAD_URL Where to download the archives from instead of the
#                     release (for testing a local build; needs a version)
#
# The install directory is added to your user PATH if it isn't there already.
# Running it again updates envx in place.

param(
  [string]$Version = $(if ($env:ENVX_VERSION) { $env:ENVX_VERSION } else { 'latest' }),
  [string]$InstallDir = $(if ($env:ENVX_INSTALL_DIR) { $env:ENVX_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\envx' })
)

function Resolve-LatestVersion {
  param([string]$Repo)

  $request = [System.Net.HttpWebRequest]::Create("https://github.com/$Repo/releases/latest")
  $request.Method = 'HEAD'
  $request.AllowAutoRedirect = $false
  $request.UserAgent = 'envx-installer'

  $response = $null
  try {
    $response = [System.Net.HttpWebResponse]$request.GetResponse()
    $location = $response.Headers['Location']
  } catch [System.Net.WebException] {
    if ($_.Exception.Response) {
      $location = $_.Exception.Response.Headers['Location']
    } else {
      throw
    }
  } finally {
    if ($response) {
      $response.Close()
    }
  }

  if (-not $location -or $location -notmatch '/releases/tag/v([^/]+)$') {
    throw "envx install: could not find the latest release of ${Repo}: $location"
  }

  return $Matches[1]
}

# Errors are thrown rather than calling exit, which would close the window of
# anyone running this through `irm | iex`.
function Install-Envx {
  param([string]$Version, [string]$InstallDir)

  $ErrorActionPreference = 'Stop'
  # The progress bar makes downloads much slower in Windows PowerShell.
  $ProgressPreference = 'SilentlyContinue'
  # Windows PowerShell 5.1 doesn't enable TLS 1.2, which GitHub requires, by default.
  [Net.ServicePointManager]::SecurityProtocol =
    [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

  $repo = 'go-envx/envx'

  # PROCESSOR_ARCHITEW6432 is set when a 32-bit shell runs on 64-bit Windows.
  $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
  $arch = switch ($cpu.ToUpperInvariant()) {
    'AMD64' { 'amd64' }
    'X64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "envx install: unsupported architecture: $cpu" }
  }

  if ($Version -eq 'latest') {
    if ($env:ENVX_DOWNLOAD_URL) {
      throw 'envx install: ENVX_DOWNLOAD_URL needs a version, not latest'
    }
    $Version = Resolve-LatestVersion -Repo $repo
  }
  $Version = $Version -replace '^v', ''
  if ($Version -notmatch '^[A-Za-z0-9.+-]+$') {
    throw "envx install: invalid version: $Version"
  }

  $archive = "envx_${Version}_windows_${arch}.zip"
  $baseUrl = if ($env:ENVX_DOWNLOAD_URL) { $env:ENVX_DOWNLOAD_URL } else { "https://github.com/$repo/releases/download/v$Version" }
  $tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
  New-Item -ItemType Directory -Path $tmp | Out-Null

  try {
    Write-Host "Downloading envx $Version (windows/$arch)..."
    $zip = Join-Path $tmp $archive
    $sums = Join-Path $tmp 'checksums.txt'
    Invoke-WebRequest -UseBasicParsing "$baseUrl/$archive" -OutFile $zip
    Invoke-WebRequest -UseBasicParsing "$baseUrl/checksums.txt" -OutFile $sums

    $expected = Get-Content $sums |
      ForEach-Object { $f = $_ -split '\s+'; if ($f[1] -eq $archive) { $f[0] } } |
      Select-Object -First 1
    if (-not $expected) {
      throw "envx install: no checksum for $archive in checksums.txt"
    }
    $actual = (Get-FileHash -Algorithm SHA256 $zip).Hash
    if ($actual -ne $expected) {
      throw "envx install: checksum mismatch for $archive (expected $expected, got $actual)"
    }

    Expand-Archive -Path $zip -DestinationPath $tmp -Force
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $exe = Join-Path $InstallDir 'envx.exe'
    try {
      Copy-Item (Join-Path $tmp 'envx.exe') $exe -Force
    } catch {
      throw "envx install: could not write $exe. Close any running envx and try again. $_"
    }
  } finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
  }

  Write-Host "Installed envx v$Version to $exe"

  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  $entries = @($userPath -split ';' | Where-Object { $_ } | ForEach-Object { $_.TrimEnd('\') })
  if ($entries -notcontains $InstallDir.TrimEnd('\')) {
    $newPath = (@($entries) + $InstallDir) -join ';'
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    $env:Path = "$env:Path;$InstallDir"
    Write-Host ""
    Write-Host "Added $InstallDir to your user PATH. Open a new terminal to use envx there."
  }
}

Install-Envx -Version $Version -InstallDir $InstallDir
