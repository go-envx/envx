const { spawnSync } = require('node:child_process')
const { createHash } = require('node:crypto')
const {
  chmodSync,
  copyFileSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} = require('node:fs')
const { tmpdir } = require('node:os')
const { join } = require('node:path')

const REPO = 'go-envx/envx'

const TARGETS = {
  'linux-x64': { goos: 'linux', goarch: 'amd64', ext: 'tar.gz', binName: 'envx' },
  'linux-arm64': { goos: 'linux', goarch: 'arm64', ext: 'tar.gz', binName: 'envx' },
  'darwin-x64': { goos: 'darwin', goarch: 'amd64', ext: 'tar.gz', binName: 'envx' },
  'darwin-arm64': { goos: 'darwin', goarch: 'arm64', ext: 'tar.gz', binName: 'envx' },
  'win32-x64': {
    goos: 'windows',
    goarch: 'amd64',
    ext: 'zip',
    binName: 'envx.exe',
  },
  'win32-arm64': {
    goos: 'windows',
    goarch: 'arm64',
    ext: 'zip',
    binName: 'envx.exe',
  },
}

/** Map Node platform and architecture to GoReleaser archive metadata. */
function resolvePlatform(platform, arch) {
  return TARGETS[`${platform}-${arch}`] ?? null
}

/** Build the GoReleaser archive filename for a version and platform target. */
function archiveName(version, target) {
  const cleanVersion = version.replace(/^v/, '')
  return `envx_${cleanVersion}_${target.goos}_${target.goarch}.${target.ext}`
}

/** Extract the expected SHA-256 hex digest for a file from checksums.txt. */
function parseChecksum(checksumsText, fileName) {
  for (const line of checksumsText.split(/\r?\n/)) {
    const match = line.match(/^([0-9a-fA-F]{64})\s+(.+)$/)
    if (match && match[2].trim() === fileName) {
      return match[1].toLowerCase()
    }
  }
  return null
}

/** Verify a buffer's SHA-256 digest matches the expected lowercase hex string. */
function verifySha256(buffer, expectedHex) {
  const actual = createHash('sha256').update(buffer).digest('hex')
  return actual === expectedHex.toLowerCase()
}

async function fetchBuffer(url) {
  const res = await fetch(url)
  if (!res.ok) {
    throw new Error(`HTTP ${res.status} fetching ${url}`)
  }
  return Buffer.from(await res.arrayBuffer())
}

function extractBinary(archivePath, tmpDir, target) {
  if (target.ext === 'tar.gz') {
    const res = spawnSync('tar', ['-xzf', archivePath, '-C', tmpDir, target.binName], {
      stdio: 'inherit',
    })
    if (res.error || res.status !== 0) {
      throw new Error(`Failed to extract ${archivePath} with tar.`)
    }
    return
  }

  const tarRes = spawnSync('tar', ['-xf', archivePath, '-C', tmpDir, target.binName], {
    stdio: 'ignore',
  })
  if (!tarRes.error && tarRes.status === 0) {
    return
  }

  const escapedArchive = archivePath.replace(/'/g, "''")
  const escapedDir = tmpDir.replace(/'/g, "''")
  const psCmd =
    `Expand-Archive -Path '${escapedArchive}' ` +
    `-DestinationPath '${escapedDir}' -Force`
  const psRes = spawnSync('powershell', ['-NoProfile', '-Command', psCmd], {
    stdio: 'inherit',
  })
  if (psRes.error || psRes.status !== 0) {
    throw new Error(`Failed to extract ${archivePath}.`)
  }
}

/** Download, verify, and install the envx binary for the current platform. */
async function installBinary() {
  const pkgPath = join(__dirname, '..', 'package.json')
  const pkg = JSON.parse(readFileSync(pkgPath, 'utf8'))
  const rawVersion = process.env.ENVX_VERSION || pkg.version
  const cleanVersion = rawVersion.replace(/^v/, '')

  if (!cleanVersion || cleanVersion === '0.0.0') {
    throw new Error(
      'Cannot install envx: version is 0.0.0 (set ENVX_VERSION to test locally).',
    )
  }

  const target = resolvePlatform(process.platform, process.arch)
  if (!target) {
    throw new Error(
      `Unsupported platform for @go-envx/envx: ${process.platform}-${process.arch}`,
    )
  }

  const fileName = archiveName(cleanVersion, target)
  const baseUrl = `https://github.com/${REPO}/releases/download/v${cleanVersion}`
  const [archiveBuf, checksumsBuf] = await Promise.all([
    fetchBuffer(`${baseUrl}/${fileName}`),
    fetchBuffer(`${baseUrl}/checksums.txt`),
  ])

  const expectedHex = parseChecksum(checksumsBuf.toString('utf8'), fileName)
  if (!expectedHex) {
    throw new Error(`Checksum entry for ${fileName} not found in checksums.txt.`)
  }
  if (!verifySha256(archiveBuf, expectedHex)) {
    throw new Error(`SHA-256 verification failed for ${fileName}.`)
  }

  const tmpDir = mkdtempSync(join(tmpdir(), 'envx-npm-'))
  try {
    const archivePath = join(tmpDir, fileName)
    writeFileSync(archivePath, archiveBuf)
    extractBinary(archivePath, tmpDir, target)

    const destPath = join(__dirname, '..', 'bin', target.binName)
    copyFileSync(join(tmpDir, target.binName), destPath)
    if (process.platform !== 'win32') {
      chmodSync(destPath, 0o755)
    }
  } finally {
    rmSync(tmpDir, { recursive: true, force: true })
  }
}

if (require.main === module) {
  installBinary().catch((err) => {
    console.error(`envx install failed: ${err.message}`)
    process.exit(1)
  })
} else {
  module.exports = {
    archiveName,
    installBinary,
    parseChecksum,
    resolvePlatform,
    verifySha256,
  }
}
