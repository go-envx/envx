package cli

import (
	"fmt"
	"runtime"
)

// BuildInfo holds link-time build metadata rendered by the --version flag.
type BuildInfo struct {
	// Version is the semantic version or VCS tag of the build.
	Version string
	// Commit is the VCS revision the binary was built from.
	Commit string
	// Date is the build timestamp.
	Date string
}

// formatVersion formats info into a multi-line version string including the Go
// toolchain version and target platform.
func formatVersion(info BuildInfo) string {
	return fmt.Sprintf(
		"%s\ncommit: %s\nbuilt:  %s\n%s %s/%s",
		info.Version, info.Commit, info.Date,
		runtime.Version(), runtime.GOOS, runtime.GOARCH,
	)
}
