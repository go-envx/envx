$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Repo = 'go-envx/envx'
$InstallDir = if ($env:ENVX_INSTALL_DIR) {
  $env:ENVX_INSTALL_DIR
} else {
  Join-Path $env:LOCALAPPDATA 'Programs\envx'
}

function Get-TargetArch {
  $rawArch = $null
  try {
    $rawArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
  } catch {
    $rawArch = $env:PROCESSOR_ARCHITECTURE
  }

  switch ($rawArch.ToUpperInvariant()) {
    'X64' { return 'amd64' }
    'AMD64' { return 'amd64' }
    'ARM64' { return 'arm64' }
    default { throw "Unsupported architecture: $rawArch" }
  }
}

function Resolve-ReleaseTag {
  if ($env:ENVX_VERSION) {
    return 'v' + $env:ENVX_VERSION.TrimStart('v')
  }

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

  if (-not $location -or $location -notmatch '/tag/(v[^/]+)$') {
    throw "Could not determine latest release tag from GitHub redirect: $location"
  }

  return $Matches[1]
}

$Arch = Get-TargetArch
$Tag = Resolve-ReleaseTag
$Version = $Tag.TrimStart('v')
$Archive = "envx_${Version}_windows_${Arch}.zip"
$BaseUrl = "https://github.com/$Repo/releases/download/$Tag"

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("envx-install-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null

try {
  $ArchivePath = Join-Path $TmpDir $Archive
  $ChecksumsPath = Join-Path $TmpDir 'checksums.txt'

  Write-Host "Downloading envx $Tag (windows/$Arch)..."
  Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Archive" -OutFile $ArchivePath
  Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/checksums.txt" -OutFile $ChecksumsPath

  $ExpectedLine = Get-Content -Path $ChecksumsPath | Where-Object {
    $_ -match ("^([0-9a-fA-F]{64})\s+" + [regex]::Escape($Archive) + "$")
  } | Select-Object -First 1

  if (-not $ExpectedLine) {
    throw "Checksum entry for $Archive not found in checksums.txt."
  }

  $ExpectedHash = ($ExpectedLine -split '\s+')[0].ToLowerInvariant()
  $ActualHash = (Get-FileHash -Path $ArchivePath -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($ActualHash -ne $ExpectedHash) {
    throw "Checksum verification failed for $Archive (expected $ExpectedHash, got $ActualHash)."
  }

  $ExtractDir = Join-Path $TmpDir 'extract'
  Expand-Archive -Path $ArchivePath -DestinationPath $ExtractDir -Force

  New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
  $TargetExe = Join-Path $InstallDir 'envx.exe'
  Copy-Item -Path (Join-Path $ExtractDir 'envx.exe') -Destination $TargetExe -Force

  $NormalizedInstallDir = $InstallDir.TrimEnd('\')
  $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  $PathEntries = @()
  if ($UserPath) {
    $PathEntries = $UserPath -split ';' | Where-Object { $_ } | ForEach-Object { $_.TrimEnd('\') }
  }

  if ($PathEntries -notcontains $NormalizedInstallDir) {
    $NewUserPath = if ($UserPath) { "$($UserPath.TrimEnd(';'));$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable('Path', $NewUserPath, 'User')
    $env:Path = "$env:Path;$InstallDir"
    Write-Host "Added $InstallDir to your user PATH."
  }

  Write-Host "Installed envx $Tag to $TargetExe"
} finally {
  Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
