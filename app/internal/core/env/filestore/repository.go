package filestore

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

var _ env.NamespaceReader = Repository{}

// Repository reads single-file namespace definitions. The zero value is ready to use.
type Repository struct{}

// Load reads the YAML namespace file at includePath, appending .yaml if absent.
func (Repository) Load(includePath string) (env.NamespaceFile, error) {
	path := strings.TrimSuffix(includePath, ".yaml") + ".yaml"
	data, err := filex.Read(path)
	if err != nil {
		return env.NamespaceFile{}, fmt.Errorf("loading namespace file %s: %w", path, err)
	}
	return env.NamespaceFile{Data: data, SourcePath: path}, nil
}
