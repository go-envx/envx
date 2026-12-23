// Package env implements environment workflows: get, explain, diff,
// materialization, and run. Host values come from the process environment and
// the machine-local env file. Namespace files, value resolution, and process
// execution are supplied by adapters.
//
// Every value and finding comes from package resolve. A workflow here only
// selects variables and decides what a failure means: Get returns it, Explain
// reports it, and Materialize rejects the environment or, when tolerant, warns.
// Diff stops before evaluation and compares values as declared.
package env
