package cmd

import "testing"

func TestCompletion(t *testing.T) {
	checkOutput(t, []outputCase{
		{args: []string{"completion", "bash"}, want: "bash completion"},
		{args: []string{"completion", "zsh"}, want: "#compdef homie"},
		{args: []string{"completion", "fish"}, wantErr: true},
	})
}
