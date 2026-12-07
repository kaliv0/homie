package config

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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
		got.PreviewMaxLines != want.PreviewMaxLines ||
		got.PreviewLineWrap != want.PreviewLineWrap {
		t.Fatalf("got min=%d pos=%q width=%d exact=%v maxLines=%d wrap=%v, want min=%d pos=%q width=%d exact=%v maxLines=%d wrap=%v",
			got.MinSearchMatches, got.PromptPosition, got.PreviewWidthPercent, got.ExactMatchOnly, got.PreviewMaxLines, got.PreviewLineWrap,
			want.MinSearchMatches, want.PromptPosition, want.PreviewWidthPercent, want.ExactMatchOnly, want.PreviewMaxLines, want.PreviewLineWrap)
	}
}

func defaultFinderConfig() Config {
	return Config{
		MinSearchMatches:    DefaultMinSearchMatches,
		PromptPosition:      DefaultPromptPosition,
		PreviewWidthPercent: DefaultPreviewWidthPercent,
		ExactMatchOnly:      false,
		PreviewMaxLines:     DefaultPreviewMaxLines,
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
				PreviewMaxLines:     12,
				PreviewLineWrap:     true,
			},
			want: Config{
				MinSearchMatches:    3,
				PromptPosition:      PromptTop,
				PreviewWidthPercent: 30,
				ExactMatchOnly:      true,
				PreviewMaxLines:     12,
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
		{
			name:   "preview max lines negative",
			before: Config{MinSearchMatches: 1, PromptPosition: PromptBottom, PreviewWidthPercent: 50, PreviewMaxLines: -3},
			want: Config{
				MinSearchMatches:    1,
				PromptPosition:      PromptBottom,
				PreviewWidthPercent: 50,
				PreviewMaxLines:     DefaultPreviewMaxLines,
			},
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
	tests := []struct {
		name      string
		before    Config
		verbose   bool
		wantEmpty bool
		wantSub   []string
	}{
		{
			name:      "silent when not verbose",
			before:    Config{Keep: -1, TTL: -1, Threshold: -1, Limit: -1, MinSearchMatches: 0, PreviewWidthPercent: 0},
			wantEmpty: true,
		},
		{
			name: "silent for zero ttl when verbose",
			before: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, TTL: 0, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent,
			},
			verbose:   true,
			wantEmpty: true,
		},
		{
			name:    "warns when verbose and negative",
			before:  Config{Keep: -2, TTL: -2, Threshold: -3, Limit: -4},
			verbose: true,
			wantSub: []string{"keep", "ttl", "threshold", "limit"},
		},
		{
			name: "warns finder clamps when verbose",
			before: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: 0, PromptPosition: "side", PreviewWidthPercent: 0, PreviewMaxLines: -1,
			},
			verbose: true,
			wantSub: []string{"min_search_matches", "prompt_position", "preview_width_percent", "preview_max_lines"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.before
			c.Verbose = tt.verbose
			stderr := captureStderr(t, c.normalize)

			if tt.wantEmpty {
				if stderr != "" {
					t.Fatalf("expected no warnings, got %q", stderr)
				}
				return
			}
			if stderr == "" {
				t.Fatal("expected warnings, got none")
			}
			joined := strings.ToLower(stderr)
			for _, key := range tt.wantSub {
				if !strings.Contains(joined, key) {
					t.Errorf("expected warning mentioning %q, got %q", key, stderr)
				}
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
				PreviewMaxLines: DefaultPreviewMaxLines, PreviewLineWrap: DefaultPreviewLineWrap,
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
			yaml: "min_search_matches: 4\nprompt_position: top\npreview_width_percent: 40\nexact_match_only: true\npreview_max_lines: 8\npreview_line_wrap: true\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: 4, PromptPosition: PromptTop, PreviewWidthPercent: 40,
				ExactMatchOnly: true, PreviewMaxLines: 8, PreviewLineWrap: true,
			},
		},
		{
			name: "exact match only false",
			yaml: "exact_match_only: false\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: false,
				PreviewMaxLines: DefaultPreviewMaxLines,
			},
		},
		{
			name: "finder clamps from yaml",
			yaml: "min_search_matches: 0\nprompt_position: SIDE\npreview_width_percent: 0\npreview_max_lines: -2\n",
			want: Config{
				Keep: DefaultKeep, Threshold: DefaultThreshold, Limit: DefaultLimit,
				MinSearchMatches: DefaultMinSearchMatches, PromptPosition: DefaultPromptPosition,
				PreviewWidthPercent: DefaultPreviewWidthPercent, ExactMatchOnly: true,
				PreviewMaxLines: DefaultPreviewMaxLines,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Parse(viperFromYAML(t, tt.yaml))
			assertNormalized(t, *cfg, tt.want)
			assertFinderNormalized(t, *cfg, tt.want)
		})
	}

	t.Run("expands log file path", func(t *testing.T) {
		cfg := Parse(viperFromYAML(t, "log_file: ~/homie.log\n"))
		want := filepath.Join(tmpDir, "homie.log")
		if cfg.LogFile != want {
			t.Errorf("LogFile = %q, want %q", cfg.LogFile, want)
		}
	})

	t.Run("expands pid file path", func(t *testing.T) {
		cfg := Parse(viperFromYAML(t, "pid_file: ~/state/homie.pid\n"))
		want := filepath.Join(tmpDir, "state", "homie.pid")
		if cfg.PIDFile != want {
			t.Errorf("PIDFile = %q, want %q", cfg.PIDFile, want)
		}
	})

	t.Run("default pid file from XDG_RUNTIME_DIR", func(t *testing.T) {
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(tmpDir, "runtime"))
		cfg := Parse(viperFromYAML(t, ""))
		want := filepath.Join(tmpDir, "runtime", pidFileName)
		if cfg.PIDFile != want {
			t.Errorf("PIDFile = %q, want %q", cfg.PIDFile, want)
		}
	})
}

func TestResolvePIDFileDefault_fallbacks(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")

	t.Run("linux without XDG_RUNTIME_DIR", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("linux-only fallback")
		}
		cfg := Parse(viperFromYAML(t, ""))
		want := filepath.Join(runDir, strconv.Itoa(os.Getuid()), pidFileName)
		if cfg.PIDFile != want {
			t.Fatalf("PIDFile = %q, want %q", cfg.PIDFile, want)
		}
	})

	t.Run("darwin without XDG_RUNTIME_DIR", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("darwin-only fallback")
		}
		cfg := Parse(viperFromYAML(t, ""))
		want := filepath.Join(os.TempDir(), pidFileName)
		if cfg.PIDFile != want {
			t.Fatalf("PIDFile = %q, want %q", cfg.PIDFile, want)
		}
	})
}

func TestPreparePIDFile_createsParentDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "homie.pid")
	cfg := Parse(viperFromYAML(t, "pid_file: "+path+"\n"))

	if err := cfg.PreparePIDFile(); err != nil {
		t.Fatalf("PreparePIDFile() failed: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatalf("expected parent directory to be created: %v", err)
	}
}
