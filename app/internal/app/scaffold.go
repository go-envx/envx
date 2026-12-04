package app

import (
	"github.com/go-envx/envx/app/v2/internal/core/scaffold"
)

// NewScaffoldService returns the scaffold service over the embedded templates; it
// needs no workspace.
func (Factory) NewScaffoldService() (*scaffold.Service, error) {
	return &scaffold.Service{}, nil
}
