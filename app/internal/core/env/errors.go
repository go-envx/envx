package env

import (
	"errors"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
)

var (
	// ErrProjectNotFound indicates that a requested project is not declared.
	ErrProjectNotFound = resolve.ErrProjectNotFound
	// ErrKeyNotFound indicates a requested variable is not in the environment.
	ErrKeyNotFound = errors.New("key not found")
	// ErrUnresolved indicates a materializing operation found values that did
	// not resolve.
	ErrUnresolved = errors.New("unresolved values")
)
