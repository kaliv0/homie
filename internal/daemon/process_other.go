//go:build !linux && !darwin

package daemon

import "fmt"

func processArgs(pid int) ([]string, error) {
	return nil, fmt.Errorf("process identity check (pid %d): %w", pid, ErrUnsupportedPlatform)
}
