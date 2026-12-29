//go:build unix

package cli

import (
	"os"
	"strings"
)

// Danish says whether the computer speaks Danish. The same rule as in linux.sh.
func Danish() bool {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			return strings.HasPrefix(value, "da")
		}
	}
	return false
}
