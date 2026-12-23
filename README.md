<div align="center">

<a href="https://go-envx.github.io/envx/">
  <img src="docs/src/assets/logo.png" alt="envx logo" width="200" height="200" />
</a>

# envx: Config Manager

**Environment variables, without the .env sprawl**

[![Release](https://img.shields.io/github/v/release/go-envx/envx?sort=semver)](https://github.com/go-envx/envx/releases) [![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev/) [![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

[Installation](https://go-envx.github.io/envx/guide/installation/) &bull; [Getting Started](https://go-envx.github.io/envx/guide/getting-started/) &bull; [Commands](https://go-envx.github.io/envx/commands/overview/) &bull; [Contributing](https://go-envx.github.io/envx/contribute/)

</div>

---

Replace scattered `.env` files with validated YAML configs shared across projects and environments, with secrets encrypted in Git or pulled from your vault.

- **Config that lives in Git** — Keep config for every project and environment in Git as validated YAML with built-in schema validation, without needing an external config manager.
- **Secrets, your way** — Commit post-quantum encrypted secrets, or resolve them live from 1Password, Bitwarden, or Passwordstate.
- **Trace every value** — See which file and key each value came from, diff environments, and validate the whole workspace in CI.
- **Run & ship anywhere** — Inject values into any process, emit Kubernetes, JSON, or dotenv, and pack environment-scoped slices for containers.
