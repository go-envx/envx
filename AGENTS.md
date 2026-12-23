## Task

- [Task](https://taskfile.dev/) is the universal task runner for _all_ apps and packages. Run `task --list` to see all available tasks.
- When creating new apps or packages, it is recommended that a `clean`, `fix`, `check`, and `test` task be added in the projects `Taskfile.yaml`.
- Task names follow Turborepo-style conventions: `fix` writes changes, while `lint`, `typecheck`, and `check` (which runs the others) are read-only. The root `fix` and `check` cover the whole repository, while the root `lint` runs only Biome. Only the root `Taskfile.yaml` has a `ci` task, which runs the full suite; keep it in sync with `.github/workflows/ci.yaml`.
- _IMPORTANT_: Prior to running any command, you must refer to `task --list`. If it is possible to run the command via `task`, that is preferable.
- The root `Taskfile.yaml` imports all subdirectory taskfiles. Run imported tasks as `task <include>:<task-name>` (for example, `task envx:check`) instead of `task --dir app/ check`.
- Only run `docs:check` when files under `docs/` are updated; do not run them for changes outside that directory.

## Agent Skills

- Skills are defined in `./.agents/skills`. Unless specifically asked to ignore them, skills should be heavily utilized and selected based on relevancy to the current task.
