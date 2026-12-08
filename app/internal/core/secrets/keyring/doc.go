// Package keyring resolves private keys from the ENVX_PRIVATE_KEY process
// variable or the git-ignored local keys file (envx.local.keys), matching each
// key by its keypair identifier, and appends new keys to that file.
package keyring
