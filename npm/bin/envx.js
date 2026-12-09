#!/usr/bin/env node

const { spawnSync } = require('node:child_process')
const { existsSync } = require('node:fs')
const { join } = require('node:path')
const { resolvePlatform } = require('../lib/install.js')

function run() {
  const target = resolvePlatform(process.platform, process.arch)
  if (!target) {
    console.error(
      `Unsupported platform for @go-envx/envx: ${process.platform}-${process.arch}`,
    )
    process.exit(1)
  }

  const binPath = join(__dirname, target.binName)
  if (!existsSync(binPath)) {
    console.error(
      `envx binary not found at ${binPath}. If install scripts were skipped, run "npm rebuild @go-envx/envx" or reinstall without --ignore-scripts.`,
    )
    process.exit(1)
  }

  const result = spawnSync(binPath, process.argv.slice(2), { stdio: 'inherit' })
  if (result.error) {
    console.error(`Failed to run ${binPath}: ${result.error.message}`)
    process.exit(1)
  }
  if (result.signal) {
    process.kill(process.pid, result.signal)
  }
  process.exit(result.status ?? 1)
}

run()
