import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { describe, it } from 'node:test'

const require = createRequire(import.meta.url)
const { PLATFORMS, binaryName, resolveBinary } = require('./envx.js')

describe('resolveBinary', () => {
  const resolveOk = (id) => `/node_modules/${id}`

  it('resolves the binary from the matching platform package', () => {
    assert.equal(
      resolveBinary('linux', 'x64', {}, resolveOk),
      '/node_modules/@go-envx/envx-linux-x64/envx',
    )
  })

  it('uses envx.exe on Windows', () => {
    assert.equal(
      resolveBinary('win32', 'arm64', {}, resolveOk),
      '/node_modules/@go-envx/envx-win32-arm64/envx.exe',
    )
  })

  it('prefers ENVX_BINARY when set', () => {
    assert.equal(
      resolveBinary('linux', 'x64', { ENVX_BINARY: '/tmp/envx' }, resolveOk),
      '/tmp/envx',
    )
  })

  it('rejects unsupported platforms', () => {
    assert.throws(
      () => resolveBinary('aix', 'ppc64', {}, resolveOk),
      /does not support aix-ppc64/,
    )
  })

  it('explains a missing platform package', () => {
    const missing = () => {
      throw new Error('Cannot find module')
    }
    assert.throws(
      () => resolveBinary('darwin', 'arm64', {}, missing),
      /@go-envx\/envx-darwin-arm64 is not installed.*optional dependencies/,
    )
  })
})

describe('PLATFORMS', () => {
  it('names each package after its platform', () => {
    for (const [target, name] of Object.entries(PLATFORMS)) {
      assert.equal(name, `@go-envx/envx-${target}`)
    }
  })

  it('matches the targets GoReleaser builds', () => {
    const config = readFileSync(new URL('../.goreleaser.yaml', import.meta.url), 'utf8')
    // Read the `- item` lines directly under `key:`.
    const list = (key) => {
      const items = []
      for (const line of config.split(`${key}:\n`)[1].split('\n')) {
        if (!line.trim().startsWith('- ')) break
        items.push(line.trim().slice(2))
      }
      return items
    }
    const os = { linux: 'linux', darwin: 'darwin', windows: 'win32' }
    const arch = { amd64: 'x64', arm64: 'arm64' }
    const built = list('goos').flatMap((o) =>
      list('goarch').map((a) => `${os[o]}-${arch[a]}`),
    )
    assert.deepEqual(built.sort(), Object.keys(PLATFORMS).sort())
  })

  it('uses a .exe only on Windows', () => {
    assert.equal(binaryName('win32'), 'envx.exe')
    assert.equal(binaryName('linux'), 'envx')
  })
})
