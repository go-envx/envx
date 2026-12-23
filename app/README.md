# envx App Architecture

Implements the `envx` CLI in Go, covering workspace manifest loading, layered environment merging, local and external secret resolution, environment emission, packaging, and validation.

## Directory Layout

```text
app/
├── cmd/envx/           # Binary entry point and exit-code mapping
├── internal/
│   ├── app/            # Composition root wiring core features (no business logic)
│   ├── cli/            # Root Cobra command, --config binding, and command registration
│   ├── core/           # Vertical-slice feature domains (see Core Features Matrix below)
│   ├── lib/            # Generic, application-agnostic utility packages
│   └── testutil/       # Shared test helpers
└── test/e2e/           # End-to-end integration tests (`e2e` build tag)
```

## Core Features Matrix

Each domain under `internal/core/` is a vertical slice; the matrix shows which domains own a `filestore` persistence layer or `cli` subcommands.

| Domain            | `filestore` | `cli` | Description                                                         |
| ----------------- | :---------: | :---: | ------------------------------------------------------------------- |
| **`diagnostic/`** |      —      |   —   | Diagnostic codes, severity levels, and resolution hints             |
| **`value/`**      |      —      |   —   | Value model and reference types shared across resolvers             |
| **`workspace/`**  |     Yes     |  Yes  | `envx.yaml` manifest loading, settings, and shared CLI flags        |
| **`secrets/`**    |     Yes     |  Yes  | Encrypted local secrets, keypairs, and `secret://` resolution       |
| **`external/`**   |      —      |   —   | External secret providers (1Password, Bitwarden, Passwordstate)     |
| **`namespace/`**  |     Yes     |   —   | Namespace file format: reading, parsing, schema rules, and encoding |
| **`resolve/`**    |      —      |   —   | The one resolution pipeline: merging, substitution, and validation  |
| **`env/`**        |      —      |  Yes  | `get`, `run`, `explain`, and `diff` over the resolution pipeline    |
| **`emit/`**       |      —      |  Yes  | Renders resolved environments to `.env`, JSON, and Kubernetes YAML  |
| **`pack/`**       |      —      |  Yes  | Bundles workspace manifests, env files, and encrypted secrets       |
| **`scaffold/`**   |      —      |  Yes  | Scaffolds starter workspaces from embedded templates (`create`)     |
| **`validate/`**   |      —      |  Yes  | Validates workspace config, env files, and secret references        |

## Dependency Graph

Arrows show direct imports and service dependencies wired across `core/` boundaries by `internal/app/`. `diagnostic/` is omitted because most domains import it.

### Environment & secret resolution

```mermaid
flowchart TD
  emit["emit/"] --> env["env/"]
  env --> resolve["resolve/"]
  resolve --> namespace["namespace/"]
  resolve --> workspace["workspace/"]
  resolve -.->|deps| secrets["secrets/"]
  resolve -.->|deps| external["external/"]

  secrets --> workspace
  secrets --> value["value/"]
  external --> value
```

### Workspace tooling

```mermaid
%%{init: {'flowchart': {'rankSpacing': 85}}}%%
flowchart TD
  validate["validate/"] --> env["env/"]
  validate --> secrets["secrets/"]
  validate --> external["external/"]
  validate --> workspace["workspace/"]

  pack["pack/"] --> resolve["resolve/"]
  pack --> namespace["namespace/"]
  pack --> secrets
  pack --> workspace
  scaffold["scaffold/"] --> workspace
```

## Tasks & Conventions

- All [tasks](Taskfile.yaml) run via [Task](https://taskfile.dev/) under `envx:` from the repo root (`task --list` for all targets); see [docs](../docs/) or the [root README](../README.md) for user-facing command docs.
- **Run `task envx:fix` and `task envx:check` before committing.** `fix` formats and auto-fixes lint issues (`golangci-lint`); `check` is read-only and verifies formatting, lints for the current OS, macOS, and Windows, and scans for vulnerabilities (`govulncheck`).
- Run tests with `task envx:test:unit`, `task envx:test:e2e`, or `task envx:test`.
- Every `internal/` package has a `doc.go`, and functions/types use `// ----` block-header doc comments.
