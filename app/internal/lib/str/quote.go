package str

import (
	"strconv"
	"strings"
)

// QuotePath returns path double-quoted when it contains a space, and returns
// path unchanged otherwise.
func QuotePath(path string) string {
	if strings.Contains(path, " ") {
		return strconv.Quote(path)
	}
	return path
}
