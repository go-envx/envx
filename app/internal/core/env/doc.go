// Package env implements environment workflows: get, explain, diff,
// materialization, and run. Host values come from the process environment and
// the machine-local env file. Namespace files, value resolution, and process
// execution are supplied by adapters.
//
// # Value pipeline
//
// The pipeline_* files implement the value pipeline shared by read operations.
// Building the merged environment is eager:
//
//  1. load and parse: each included namespace file is parsed into upper-snake
//     keys with schemas, unresolved scalar or list leaves, and dotted source
//     paths.
//  2. merge: namespaces layer in declaration order (last wins) for the active
//     environment, recording each key's winning source, shadowed sources, and
//     cross-include conflicts.
//  3. host: host variables override namespace values, or are shadowed by them
//     under overload, matched by affixed output keys. Host values are opaque
//     and never resolved or substituted.
//
// Reading values from the merged environment is lazy and per key:
//
//  4. evaluate: diagnoses one key without aborting, masks secrets unless
//     revealed, validates schemas, and tracks secret derivation.
//  5. substitute: composes {{ }} references, memoizing each key and reporting
//     cycles and missing references.
//  6. resolve: dereferences a key's leaf items through ValueResolver and
//     renders lists with the configured delimiter.
//
// Each lazy stage pulls from the next. Get and Materialize call substitute
// directly; Explain runs through evaluate.
package env
