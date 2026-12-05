//go:build darwin

package daemon

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix"
)

// processArgs returns argv for pid via sysctl kern.procargs2.
func processArgs(pid int) ([]string, error) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	if len(raw) < 4 {
		return nil, fmt.Errorf("kern.procargs2 for pid %d: short read", pid)
	}

	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	if argc == 0 {
		return nil, nil
	}

	// Layout: argc (4B), exec_path, null padding, argv[0..argc), envp...
	parts := bytes.Split(raw[4:], []byte{0})
	args := make([]string, 0, argc)
	for _, p := range parts[1:] {
		if len(p) == 0 {
			continue // skip alignment padding between exec_path and argv[0]
		}
		args = append(args, string(p))
		if len(args) == argc {
			break
		}
	}
	return args, nil
}
