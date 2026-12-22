package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ensureOutDirEmpty rejects an existing non-directory or non-empty directory
// without modifying it. A missing path is accepted.
func ensureOutDirEmpty(outDir string) error {
	info, err := os.Stat(outDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspecting output directory %s: %w", outDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf(
			"%w: %s (use --force to replace it)", ErrOutputNotDirectory, outDir,
		)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return fmt.Errorf("reading output directory %s: %w", outDir, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("%w: %s (use --force to replace it)", ErrOutputNotEmpty, outDir)
	}
	return nil
}

// ensureOutsideSources rejects an existing destination that is, or is an
// ancestor of, any protected location. Comparing file identity rather than
// path strings also catches symlinks, case-insensitive names, and bind mounts.
func (s *Service) ensureOutsideSources(outDir string) error {
	dest, err := os.Stat(outDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspecting output directory %s: %w", outDir, err)
	}
	for _, source := range s.protected {
		if s.isWithin(source, dest) {
			return fmt.Errorf("%w: %s", ErrOutputContainsSource, source)
		}
	}
	return nil
}

// isWithin reports whether source or any ancestor, as written or with symlinks
// resolved, is dest.
func (s *Service) isWithin(source string, dest fs.FileInfo) bool {
	paths := []string{source}
	if resolved, err := filepath.EvalSymlinks(source); err == nil {
		paths = append(paths, resolved)
	}
	for _, path := range paths {
		for {
			if info, err := os.Stat(path); err == nil && os.SameFile(dest, info) {
				return true
			}
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			path = parent
		}
	}
	return false
}
