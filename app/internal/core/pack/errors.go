package pack

import "errors"

var (
	// ErrOutputRequired indicates that no output directory was requested.
	ErrOutputRequired = errors.New("output directory is required")
	// ErrOutputNotEmpty indicates that the output directory exists and holds
	// entries.
	ErrOutputNotEmpty = errors.New("output directory is not empty")
	// ErrOutputNotDirectory indicates that the output path exists but is not a
	// directory.
	ErrOutputNotDirectory = errors.New("output path exists and is not a directory")
	// ErrOutputContainsSource indicates that the output directory is or contains
	// a file the bundle is read from.
	ErrOutputContainsSource = errors.New("output directory contains a pack source")
	// ErrStoreNotFile indicates that the secrets store path exists but is not a
	// regular file.
	ErrStoreNotFile = errors.New("secrets store is not a regular file")
	// ErrNoEnvironments indicates that the workspace declares no environments.
	ErrNoEnvironments = errors.New("no environments are declared in the manifest")
	// ErrEnvironmentNotDeclared indicates that an unknown environment was
	// requested.
	ErrEnvironmentNotDeclared = errors.New(
		"environment is not declared in the manifest",
	)
	// ErrProjectNotDeclared indicates that an unknown project was requested.
	ErrProjectNotDeclared = errors.New("project is not declared in the manifest")
)
