package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

const (
	DefaultLimit = 20

	DefaultTTL       = 0
	DefaultKeep      = 20
	DefaultThreshold = 500

	DefaultMinSearchMatches    = 1
	DefaultPromptPosition      = "bottom"
	DefaultPreviewWidthPercent = 50
	DefaultExactMatchOnly      = false
	DefaultPreviewMaxLines     = 0
)

// Config holds resolved homie settings after load and normalize.
type Config struct {
	LogFile             string
	PIDFile             string
	Limit               int
	TTL                 int
	Keep                int
	Threshold           int
	Verbose             bool
	MinSearchMatches    int
	PromptPosition      string
	PreviewWidthPercent int
	ExactMatchOnly      bool
	PreviewMaxLines     int
}

// Parse builds Config from a populated viper instance (after ReadConfig).
func Parse(v *viper.Viper) *Config {
	c := &Config{
		LogFile:             v.GetString(LogFile),
		PIDFile:             v.GetString(PIDFile),
		Limit:               v.GetInt(Limit),
		TTL:                 v.GetInt(TTL),
		Keep:                v.GetInt(Keep),
		Threshold:           v.GetInt(Threshold),
		Verbose:             v.GetBool(Verbose),
		MinSearchMatches:    v.GetInt(MinSearchMatches),
		PromptPosition:      v.GetString(PromptPosition),
		PreviewWidthPercent: v.GetInt(PreviewWidthPercent),
		ExactMatchOnly:      v.GetBool(ExactMatchOnly),
		PreviewMaxLines:     v.GetInt(PreviewMaxLines),
	}
	c.normalize()
	return c
}

func (c *Config) normalize() {
	warn := func(string, ...any) {}
	if c.Verbose {
		warn = func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, format, args...)
		}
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
	} {
		if *n.val < 0 {
			warn("config: %s %d is negative, using %d\n", n.name, *n.val, n.def)
			*n.val = n.def
		}
	}

	if c.MinSearchMatches < 1 {
		warn("config: %s %d is below 1, using %d\n", MinSearchMatches, c.MinSearchMatches, DefaultMinSearchMatches)
		c.MinSearchMatches = DefaultMinSearchMatches
	}
	if c.PreviewWidthPercent < 1 || c.PreviewWidthPercent > 99 {
		warn("config: %s %d outside 1-99, using %d\n", PreviewWidthPercent, c.PreviewWidthPercent, DefaultPreviewWidthPercent)
		c.PreviewWidthPercent = DefaultPreviewWidthPercent
	}
	if c.PreviewMaxLines < 0 {
		warn("config: %s %d is negative, using %d\n", PreviewMaxLines, c.PreviewMaxLines, DefaultPreviewMaxLines)
		c.PreviewMaxLines = DefaultPreviewMaxLines
	}

	pos := strings.ToLower(strings.TrimSpace(c.PromptPosition))
	switch pos {
	case "top", "bottom":
		c.PromptPosition = pos
	default:
		if c.PromptPosition != "" {
			warn("config: %s %q invalid, using %q\n", PromptPosition, c.PromptPosition, DefaultPromptPosition)
		}
		c.PromptPosition = DefaultPromptPosition
	}

	c.resolvePaths()
}
