package cmd

import (
	"strings"
	"testing"

	"github.com/kaliv0/homie/assets/ascii"
)

func TestRoot(t *testing.T) {
	if out := mustExecute(t, "--help"); !strings.Contains(out, ascii.Banner) {
		t.Errorf("homie --help: banner missing")
	}
	if out := mustExecute(t, "status", "--help"); strings.Contains(out, ascii.Banner) {
		t.Errorf("homie status --help: banner should be root-only")
	}
	if out := mustExecute(t, "--version"); !strings.Contains(out, Version()) {
		t.Errorf("homie --version = %q, want it to contain %q", out, Version())
	}
}
