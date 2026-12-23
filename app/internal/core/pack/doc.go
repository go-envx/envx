// Package pack generates a minimal, environment-scoped bundle of a workspace
// that runs through the ordinary envx pipeline.
//
// A bundle is a build artifact, not a copy: every file is generated from the
// parsed workspace, so comments, anchors, and formatting never reach it. It
// holds a manifest, one namespace file per selected project, and a secrets store
// filtered to the values those files reference. Anything that cannot affect the
// selected environments is dropped, and everything resolved at run time is kept
// as declared: schema rules, $internal variables, ${...} references to
// variables and secrets, and the prefix and suffix settings. It excludes private
// keys and public keys and decrypts nothing: ciphertext travels unchanged and
// decrypts at runtime with a key supplied through the environment.
//
// All files sit at the bundle root. A project's includes are merged into
// "<project>.yaml", with a later include replacing an earlier one's variable as
// a whole, exactly as resolution does. A key two includes declare fails the pack
// when namespaceKeyConflict is an error, since the merged file could no longer
// report it. Filenames are sanitized from project names and disambiguated
// against each other and the manifest. The secrets store is shared, so packing
// one project per output yields per-project secret isolation.
//
// # Pipeline
//
// Pack runs the stageN_* files in order and writes nothing until the last:
//
//  1. select: requested environments and projects are resolved against the
//     declared sets, preserving declared order.
//  2. plan: each project's namespaces are loaded, merged, and reduced to the
//     selected environments.
//  3. secrets: referenced values are read raw from the store and exported.
//  4. manifest: the workspace is reduced to the bundle's contents and encoded.
//     With a store it turns off the publicKeyIsMissing check, which would
//     otherwise fail validation of a bundle that omits public keys by design.
//  5. publish: the bundle is staged in a fixed scratch directory, then its
//     entries replace an existing directory's entries, or it replaces any
//     other destination path. Every failure restores the previous output, or
//     leaves it in the scratch directory, which blocks later packs until
//     recovered.
//
// Before reading sources, Pack rejects a destination that is, or is an
// ancestor of, the manifest, the secrets store, the key file, or any
// project's include directory, comparing file identity so symlinks,
// case-insensitive names, and bind mounts cannot alias a source.
package pack
