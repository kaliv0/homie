package config

import (
	"fmt"
	"strings"

	"github.com/spf13/viper"
)

const (
	PromptTop    = "top"
	PromptBottom = "bottom"
)

const (
	DefaultLimit = 20

	DefaultPromptPosition      = PromptTop
	DefaultMinSearchMatches    = 1
	DefaultPreviewWidthPercent = 50
	DefaultPreviewLineWrap     = false

	DefaultTTL       = 0 // days
	DefaultKeep      = 20
	DefaultThreshold = 500

	DefaultCleanupInterval = 12 // hours
)

// Config holds resolved homie settings after load and normalize.
type Config struct {
	LogFile             string
	PromptPosition      string
	Limit               int
	TTL                 int // days to keep history, 0 disables
	Keep                int
	Threshold           int
	MinSearchMatches    int
	PreviewWidthPercent int
	ExactMatchOnly      bool
	PreviewLineWrap     bool
	CleanupInterval     int // hours between cleanup runs, 0 disables
}

// Warning reports a clamped or unusable config value -> Key is the .homierc key it came from.
type Warning struct {
	Key string
	Msg string
}

// Route splits warnings by where to report them -> log file or terminal.
func Route(warnings []Warning, isDaemon bool) (terminal, logged []Warning) {
	for _, w := range warnings {
		switch {
		case w.Key == LogFile:
			terminal = append(terminal, w)
		case isDaemon:
			logged = append(logged, w)
		}
	}
	return terminal, logged
}

// Parse builds Config from a populated viper instance (after ReadConfig).
// It returns warnings for clamped values -> the caller decides where to report them.
func Parse(v *viper.Viper) (*Config, []Warning) {
	c := &Config{
		LogFile:             v.GetString(LogFile),
		PromptPosition:      v.GetString(PromptPosition),
		Limit:               v.GetInt(Limit),
		TTL:                 v.GetInt(TTL),
		Keep:                v.GetInt(Keep),
		Threshold:           v.GetInt(Threshold),
		MinSearchMatches:    v.GetInt(MinSearchMatches),
		PreviewWidthPercent: v.GetInt(PreviewWidthPercent),
		ExactMatchOnly:      v.GetBool(ExactMatchOnly),
		PreviewLineWrap:     v.GetBool(PreviewLineWrap),
		CleanupInterval:     v.GetInt(CleanupInterval),
	}
	return c, c.normalize()
}

func (c *Config) normalize() []Warning {
	var warnings []Warning
	warn := func(key, format string, args ...any) {
		warnings = append(warnings, Warning{Key: key, Msg: "config: " + fmt.Sprintf(format, args...)})
	}

	for _, n := range []struct {
		name string
		val  *int
		def  int
	}{
		{Limit, &c.Limit, DefaultLimit},
		{TTL, &c.TTL, DefaultTTL},
		{Keep, &c.Keep, DefaultKeep},
		{Threshold, &c.Threshold, DefaultThreshold},
		{CleanupInterval, &c.CleanupInterval, DefaultCleanupInterval},
	} {
		if *n.val < 0 {
			warn(n.name, "%s %d is negative, using %d", n.name, *n.val, n.def)
			*n.val = n.def
		}
	}

	if c.MinSearchMatches < 1 {
		warn(MinSearchMatches, "%s %d is below 1, using %d", MinSearchMatches, c.MinSearchMatches, DefaultMinSearchMatches)
		c.MinSearchMatches = DefaultMinSearchMatches
	}
	if c.PreviewWidthPercent < 1 || c.PreviewWidthPercent > 99 {
		warn(PreviewWidthPercent, "%s %d outside 1-99, using %d", PreviewWidthPercent, c.PreviewWidthPercent, DefaultPreviewWidthPercent)
		c.PreviewWidthPercent = DefaultPreviewWidthPercent
	}

	pos := strings.ToLower(strings.TrimSpace(c.PromptPosition))
	if pos != PromptTop && pos != PromptBottom {
		if c.PromptPosition != "" {
			warn(PromptPosition, "%s %q invalid, using %q", PromptPosition, c.PromptPosition, DefaultPromptPosition)
		}
		pos = DefaultPromptPosition
	}
	c.PromptPosition = pos

	if err := c.resolvePaths(); err != nil {
		warn(LogFile, "%s: %v", LogFile, err)
	}
	return warnings
}
