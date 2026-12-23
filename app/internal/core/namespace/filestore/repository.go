package filestore

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

// Repository reads single-file namespace definitions. The zero value is ready to use.
type Repository struct{}

// Load reads the YAML namespace file at includePath, appending .yaml if absent.
func (Repository) Load(includePath string) (namespace.File, error) {
	path := strings.TrimSuffix(includePath, ".yaml") + ".yaml"
	data, err := filex.Read(path)
	if err != nil {
		return namespace.File{}, fmt.Errorf("loading namespace file %s: %w", path, err)
	}
	return namespace.File{Data: data, SourcePath: path}, nil
}
