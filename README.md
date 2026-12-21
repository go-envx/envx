<div align="center">

<a href="https://go-envx.github.io/envx/">
  <img src="docs/src/assets/logo.png" alt="envx logo" width="200" height="200" />
</a>

# envx: Config Manager

**One manifest. Every environment.**

[![Release](https://img.shields.io/github/v/release/go-envx/envx?sort=semver)](https://github.com/go-envx/envx/releases) [![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev/) [![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

[Installation](https://go-envx.github.io/envx/guide/installation/) &bull; [Getting Started](https://go-envx.github.io/envx/guide/getting-started/) &bull; [Commands](https://go-envx.github.io/envx/commands/overview/) &bull; [Contributing](https://go-envx.github.io/envx/contribute/)

</div>

---

Compose per-project environments from single-file YAML namespaces with built-in schema validation, keep secrets encrypted or in your vault, and trace every resolved value back to its source.

- **Single-file namespaces & schemas** — Define per-environment values, `$type`/`$enum`/`$min`/`$max`/`$pattern`/`$required` constraints, and `$internal` composition helpers in one YAML file per namespace.
- **Secrets, your way** — Commit post-quantum encrypted secrets, or resolve them live from 1Password, Bitwarden, or Passwordstate.
- **Trace every value** — See which file and key each value came from, diff environments, and validate the whole workspace in CI.
- **Run & ship anywhere** — Inject values into any process, emit Kubernetes, JSON, or dotenv, and pack environment-scoped slices for containers.
