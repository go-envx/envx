#!/usr/bin/env node
// Launcher for the envx binary. npm installs exactly one platform package
// (an optional dependency whose `os` and `cpu` match this machine); this
// script finds the binary in it and runs it.

const { spawnSync } = require('node:child_process')

/** Node `platform-arch` to the npm package that holds that binary. */
const PLATFORMS = {
  'darwin-arm64': '@go-envx/envx-darwin-arm64',
  'darwin-x64': '@go-envx/envx-darwin-x64',
  'linux-arm64': '@go-envx/envx-linux-arm64',
  'linux-x64': '@go-envx/envx-linux-x64',
  'win32-arm64': '@go-envx/envx-win32-arm64',
  'win32-x64': '@go-envx/envx-win32-x64',
}

/** The binary's file name inside a platform package. */
function binaryName(platform) {
  return platform === 'win32' ? 'envx.exe' : 'envx'
}

/** Locate the binary, or explain why it cannot be found. */
function resolveBinary(
  platform = process.platform,
  arch = process.arch,
  env = process.env,
  resolve = require.resolve,
) {
  if (env.ENVX_BINARY) {
    return env.ENVX_BINARY
  }

  const pkg = PLATFORMS[`${platform}-${arch}`]
  if (!pkg) {
    throw new Error(
      `envx does not support ${platform}-${arch}. Supported: ` +
        `${Object.keys(PLATFORMS).join(', ')}.`,
    )
  }

  try {
    return resolve(`${pkg}/${binaryName(platform)}`)
  } catch {
    throw new Error(
      `The envx binary package ${pkg} is not installed. This usually means ` +
        'optional dependencies were skipped (for example with --omit=optional ' +
        'or --no-optional). Reinstall @go-envx/envx with optional ' +
        'dependencies enabled.',
    )
  }
}

function main() {
  let binary
  try {
    binary = resolveBinary()
  } catch (err) {
    console.error(err.message)
    process.exit(1)
  }

  const result = spawnSync(binary, process.argv.slice(2), { stdio: 'inherit' })
  if (result.error) {
    console.error(`Failed to run ${binary}: ${result.error.message}`)
    process.exit(1)
  }
  if (result.signal) {
    process.kill(process.pid, result.signal)
  }
  process.exit(result.status ?? 1)
}

if (require.main === module) {
  main()
} else {
  module.exports = { PLATFORMS, binaryName, resolveBinary }
}
