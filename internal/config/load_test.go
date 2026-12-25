package config

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func viperFromYAML(t *testing.T, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	setDefaults(v)
	if yaml == "" {
		return v
	}
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewBufferString(yaml)); err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	return v
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = orig })
	fn()
	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return buf.String()
}

func assertNormalized(t *testing.T, got, want Config) {
	t.Helper()
	if got.Keep != want.Keep || got.TTL != want.TTL || got.Threshold != want.Threshold || got.Limit != want.Limit {
		t.Fatalf("got Keep=%d TTL=%d Threshold=%d Limit=%d, want Keep=%d TTL=%d Threshold=%d Limit=%d",
			got.Keep, got.TTL, got.Threshold, got.Limit,
			want.Keep, want.TTL, want.Threshold, want.Limit)
	}
}

func assertFinderNormalized(t *testing.T, got, want Config) {
	t.Helper()
	if got.MinSearchMatches != want.MinSearchMatches ||
		got.PromptPosition != want.PromptPosition ||
		got.PreviewWidthPercent != want.PreviewWidthPercent ||
		got.ExactMatchOnly != want.ExactMatchOnly ||
		got.PreviewLineWrap != want.PreviewLineWrap {
		t.Fatalf("got min=%d pos=%q width=%d exact=%v wrap=%v, want min=%d pos=%q width=%d exact=%v wrap=%v",
			got.MinSearchMatches, got.PromptPosition, got.PreviewWidthPercent, got.ExactMatchOnly, got.PreviewLineWrap,
			want.MinSearchMatches, want.PromptPosition, want.PreviewWidthPercent, want.ExactMatchOnly, want.PreviewLineWrap)
	}
}

func defaultFinderConfig() Config {
	return Config{
		MinSearchMatches:    DefaultMinSearchMatches,
		PromptPosition:      DefaultPromptPosition,
		PreviewWidthPercent: DefaultPreviewWidthPercent,
		ExactMatchOnly:      false,
		PreviewLineWrap:     DefaultPreviewLineWrap,
	}
}

func TestConfig_normalize(t *testing.T) {
	tests := []struct {
		name   string
		before Config
		want   Config
	}{
		{
			name:   "normalizes negative values",
			before: Config{Keep: -2, TTL: -7, Threshold: -100, Limit: -4},
			want:   Config{Keep: DefaultKeep, TTL: 0, Threshold: DefaultThreshold, Limit: DefaultLimit},
		},
		{
			name:   "keeps zero keep threshold and limit",
			before: Config{Keep: 0, Threshold: 0, Limit: 0},
			want:   Config{Keep: 0, Threshold: 0, Limit: 0},
		},
		{
			name:   "keeps valid values",
			before: Config{Keep: 12, TTL: 7, Threshold: 300, Limit: 8},
			want:   Config{Keep: 12, TTL: 7, Threshold: 300, Limit: 8},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.before
			c.normalize()
			assertNormalized(t, c, tt.want)
		})
	}
}

func TestConfig_normalize_cleanupInterval(t *testing.T) {
	for _, tt := range []struct {
		name   string
		before int
		want   int
		warns  bool
	}{
		{"negative uses default", -3, DefaultCleanupInterval, true},
		{"zero disables", 0, 0, false},
		{"valid kept", 24, 24, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := Config{CleanupInterval: tt.before, MinSearchMatches: 1, PreviewWidthPercent: 50}
			warnings := c.normalize()
			if c.CleanupInterval != tt.want {
				t.Errorf("CleanupInterval = %d, want %d", c.CleanupInterval, tt.want)
			}
			warned := slices.ContainsFunc(warnings, func(w Warning) bool { return w.Key == CleanupInterval })
			if warned != tt.warns {
				t.Errorf("warned = %v, want %v", warned, tt.warns)
			}
		})
	}
}

func TestParse_cleanupInterval(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tt := range []struct {
		name string
		yaml string
		want int
	}{
		{"default", "", DefaultCleanupInterval},
		{"explicit", "cleanup_interval: 6\n", 6},
		{"zero", "cleanup_interval: 0\n", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := Parse(viperFromYAML(t, tt.yaml))
			if c.CleanupInterval != tt.want {
				t.Errorf("CleanupInterval = %d, want %d", c.CleanupInterval, tt.want)
			}
		})
	}
}

func TestConfig_normalize_finder(t *testing.T) {
	tests := []struct {
		name   string
		before Config
		want   Config
	}{
		{
			name:   "defaults when empty",
			before: Config{},
			want:   defaultFinderConfig(),
		},
		{
			name: "keeps valid finder values",
			before: Config{
				MinSearchMatches:    3,
				PromptPosition:      PromptTop,
				PreviewWidthPercent: 30,
				ExactMatchOnly:      true,
				PreviewLineWrap:     true,
			},
			want: Config{
				MinSearchMatches:    3,
				PromptPosition:      PromptTop,
				PreviewWidthPercent: 30,
				ExactMatchOnly:      true,
				PreviewLineWrap:     true,
			},
		},
		{
			name:   "min search matches below one",
			before: Config{MinSearchMatches: 0, PromptPosition: PromptBottom, PreviewWidthPercent: 50},
			want: Config{
				MinSearchMatches:    DefaultMinSearchMatches,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: 50,
			},
		},
		{
			name:   "min search matches negative",
			before: Config{MinSearchMatches: -5, PromptPosition: PromptBottom, PreviewWidthPercent: 50},
			want: Config{
				MinSearchMatches:    DefaultMinSearchMatches,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: 50,
			},
		},
		{
			name:   "preview width zero",
			before: Config{MinSearchMatches: 1, PromptPosition: PromptBottom, PreviewWidthPercent: 0},
			want: Config{
				MinSearchMatches:    1,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: DefaultPreviewWidthPercent,
			},
		},
		{
			name:   "preview width negative",
			before: Config{MinSearchMatches: 1, PromptPosition: PromptBottom, PreviewWidthPercent: -10},
			want: Config{
				MinSearchMatches:    1,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: DefaultPreviewWidthPercent,
			},
		},
		{
			name:   "preview width over 99",
			before: Config{MinSearchMatches: 1, PromptPosition: PromptBottom, PreviewWidthPercent: 100},
			want: Config{
				MinSearchMatches:    1,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: DefaultPreviewWidthPercent,
			},
		},
		{
			name:   "prompt position case and trim",
			before: Config{MinSearchMatches: 1, PromptPosition: "  TOP ", PreviewWidthPercent: 50},
			want: Config{
				MinSearchMatches:    1,
				PromptPosition:      PromptTop,
				PreviewWidthPercent: 50,
			},
		},
		{
			name:   "prompt position invalid",
			before: Config{MinSearchMatches: 1, PromptPosition: "side", PreviewWidthPercent: 50},
			want:   defaultFinderConfig(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.before
			c.normalize()
			assertFinderNormalized(t, c, tt.want)
		})
	}
}

func TestConfig_normalize_warnings(t *testing.T) {
	t.Setenv(xdgState, t.TempDir())

	tests := []struct {
		name     string
		before   Config
		wantKeys []string
	}{
		{
			name: "none for valid values and zero ttl",
			before: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, TTL: 0, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent,
			},
		},
		{
			name:     "negative values",
			before:   Config{Keep: -2, TTL: -2, Threshold: -3, Limit: -4, MinSearchMatches: 1, PreviewWidthPercent: 50},
			wantKeys: []string{"limit", "ttl", "keep", "threshold"},
		},
		{
			name: "finder clamps",
			before: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: 0, PromptPosition: "side", PreviewWidthPercent: 0,
			},
			wantKeys: []string{"min_search_matches", "preview_width_percent", "prompt_position"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.before
			var warnings []Warning
			stderr := captureStderr(t, func() { warnings = c.normalize() })

			if stderr != "" {
				t.Errorf("normalize wrote to stderr: %q", stderr)
			}
			var keys []string
			for _, w := range warnings {
				keys = append(keys, w.Key)
				if !strings.Contains(w.Msg, w.Key) {
					t.Errorf("warning %q does not mention its key %q", w.Msg, w.Key)
				}
			}
			if !slices.Equal(keys, tt.wantKeys) {
				t.Fatalf("warning keys = %q, want %q", keys, tt.wantKeys)
			}
		})
	}
}

func TestParse(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	tests := []struct {
		name string
		yaml string
		want Config
	}{
		{
			name: "defaults from empty viper",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, TTL: 0, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
				PreviewLineWrap: DefaultPreviewLineWrap,
			},
		},
		{
			name: "valid config",
			yaml: "keep: 15\nttl: 7\nlimit: 8\n",
			want: Config{
				Keep: 15, TTL: 7, Limit: 8, Threshold: DefaultThreshold,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "limit does not set keep",
			yaml: "limit: 99\nkeep: 10\n",
			want: Config{
				Keep: 10, Limit: 99, Threshold: DefaultThreshold,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "limit alone does not set keep",
			yaml: "limit: 99\n",
			want: Config{
				Keep: DefaultKeep, Limit: 99, Threshold: DefaultThreshold,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "preserves explicit zeros",
			yaml: "keep: 0\nthreshold: 0\nlimit: 0\n",
			want: Config{
				Keep: 0, Threshold: 0, Limit: 0,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "preserves zero keep only",
			yaml: "keep: 0\n",
			want: Config{
				Keep: 0, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "preserves zero threshold only",
			yaml: "threshold: 0\n",
			want: Config{
				Keep: DefaultKeep, Threshold: 0, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "ignores unknown tool key",
			yaml: "tool: xclip\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
		{
			name: "finder keys",
			yaml: "min_search_matches: 4\nprompt_position: top\npreview_width_percent: 40\nexact_match_only: true\npreview_line_wrap: true\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: 4, PromptPosition: PromptTop, PreviewWidthPercent: 40,
				ExactMatchOnly: true, PreviewLineWrap: true,
			},
		},
		{
			name: "exact match only false",
			yaml: "exact_match_only: false\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: false,
			},
		},
		{
			name: "finder clamps from yaml",
			yaml: "min_search_matches: 0\nprompt_position: SIDE\npreview_width_percent: 0\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _ := Parse(viperFromYAML(t, tt.yaml))
			assertNormalized(t, *cfg, tt.want)
			assertFinderNormalized(t, *cfg, tt.want)
		})
	}

	t.Run("expands log file path", func(t *testing.T) {
		cfg, _ := Parse(viperFromYAML(t, "log_file: ~/homie.log\n"))
		want := filepath.Join(tmpDir, "homie.log")
		if cfg.LogFile != want {
			t.Errorf("LogFile = %q, want %q", cfg.LogFile, want)
		}
	})

	t.Run("empty log file resolves to default path", func(t *testing.T) {
		state := t.TempDir()
		tests := []struct {
			name, xdg, want string
		}{
			{"xdg state home", state, filepath.Join(state, "homie", "homie.log")},
			{"home fallback", "", filepath.Join(tmpDir, ".local", "state", "homie", "homie.log")},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Setenv(xdgState, tt.xdg)
				cfg, warnings := Parse(viperFromYAML(t, ""))
				if cfg.LogFile != tt.want {
					t.Errorf("LogFile = %q, want %q", cfg.LogFile, tt.want)
				}
				if len(warnings) != 0 {
					t.Errorf("warnings = %q, want none", warnings)
				}
			})
		}
	})

	t.Run("relative log file falls back to default with warning", func(t *testing.T) {
		state := t.TempDir()
		t.Setenv(xdgState, state)
		cfg, warnings := Parse(viperFromYAML(t, "log_file: logs/homie.log\n"))
		if want := filepath.Join(state, "homie", "homie.log"); cfg.LogFile != want {
			t.Errorf("LogFile = %q, want %q", cfg.LogFile, want)
		}
		if len(warnings) != 1 || warnings[0].Key != LogFile || !strings.Contains(warnings[0].Msg, "logs/homie.log") {
			t.Errorf("warnings = %q, want one log_file warning naming the path", warnings)
		}
	})
}

func TestRoute(t *testing.T) {
	limitW := Warning{Key: Limit, Msg: "limit"}
	ttlW := Warning{Key: TTL, Msg: "ttl"}
	logW := Warning{Key: LogFile, Msg: "log_file"}

	tests := []struct {
		name         string
		isDaemon     bool
		wantTerminal []Warning
		wantLogged   []Warning
	}{
		{"daemon logs .homierc warnings", true, []Warning{logW}, []Warning{limitW, ttlW}},
		{"cli drops .homierc warnings", false, []Warning{logW}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			terminal, logged := Route([]Warning{limitW, ttlW, logW}, tt.isDaemon)
			if !slices.Equal(terminal, tt.wantTerminal) {
				t.Errorf("terminal = %v, want %v", terminal, tt.wantTerminal)
			}
			if !slices.Equal(logged, tt.wantLogged) {
				t.Errorf("logged = %v, want %v", logged, tt.wantLogged)
			}
		})
	}
}
