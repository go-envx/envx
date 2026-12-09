import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import test from 'node:test'

const require = createRequire(import.meta.url)
const {
  archiveName,
  parseChecksum,
  resolvePlatform,
  verifySha256,
} = require('./envx/lib/install.js')

test('resolvePlatform maps supported targets and rejects unsupported ones', () => {
  assert.deepEqual(resolvePlatform('linux', 'x64'), {
    goos: 'linux',
    goarch: 'amd64',
    ext: 'tar.gz',
    binName: 'envx',
  })
  assert.deepEqual(resolvePlatform('linux', 'arm64'), {
    goos: 'linux',
    goarch: 'arm64',
    ext: 'tar.gz',
    binName: 'envx',
  })
  assert.deepEqual(resolvePlatform('darwin', 'x64'), {
    goos: 'darwin',
    goarch: 'amd64',
    ext: 'tar.gz',
    binName: 'envx',
  })
  assert.deepEqual(resolvePlatform('darwin', 'arm64'), {
    goos: 'darwin',
    goarch: 'arm64',
    ext: 'tar.gz',
    binName: 'envx',
  })
  assert.deepEqual(resolvePlatform('win32', 'x64'), {
    goos: 'windows',
    goarch: 'amd64',
    ext: 'zip',
    binName: 'envx.exe',
  })
  assert.deepEqual(resolvePlatform('win32', 'arm64'), {
    goos: 'windows',
    goarch: 'arm64',
    ext: 'zip',
    binName: 'envx.exe',
  })
  assert.equal(resolvePlatform('freebsd', 'x64'), null)
  assert.equal(resolvePlatform('linux', 'ia32'), null)
})

test('archiveName formats GoReleaser archive filenames', () => {
  const unix = resolvePlatform('linux', 'x64')
  const win = resolvePlatform('win32', 'arm64')
  assert.equal(archiveName('v2.1.0', unix), 'envx_2.1.0_linux_amd64.tar.gz')
  assert.equal(archiveName('2.1.0', win), 'envx_2.1.0_windows_arm64.zip')
})

test('parseChecksum and verifySha256 validate release checksums', () => {
  const payload = Buffer.from('envx-binary-content')
  const digest = createHash('sha256').update(payload).digest('hex')
  const checksums = [
    `${'0'.repeat(64)}  envx_2.1.0_darwin_arm64.tar.gz`,
    `${digest.toUpperCase()}  envx_2.1.0_linux_amd64.tar.gz`,
  ].join('\n')

  assert.equal(parseChecksum(checksums, 'envx_2.1.0_linux_amd64.tar.gz'), digest)
  assert.equal(parseChecksum(checksums, 'missing.tar.gz'), null)
  assert.equal(verifySha256(payload, digest), true)
  assert.equal(verifySha256(payload, 'f'.repeat(64)), false)
})
