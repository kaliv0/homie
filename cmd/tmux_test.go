package cmd

import "testing"

func TestTmux(t *testing.T) {
	checkOutput(t, []outputCase{{args: []string{"tmux"}, want: "display-popup"}})
}
