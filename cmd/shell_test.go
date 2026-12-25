package cmd

import "testing"

func TestShell(t *testing.T) {
	checkOutput(t, []outputCase{
		{args: []string{"shell", "bash"}, want: "bind -x"},
		{args: []string{"shell", "ZSH"}, want: "bindkey"},
		{args: []string{"shell", "fish"}, wantErr: true},
		{args: []string{"shell"}, wantErr: true},
		{args: []string{"shell", "bash", "zsh"}, wantErr: true},
	})
}
