package config

import (
	"fmt"
	"os"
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
	DefaultPreviewMaxLines     = 0
	DefaultPreviewLineWrap     = false

	DefaultTTL       = 0
	DefaultKeep      = 20
	DefaultThreshold = 500
)

// Config holds resolved homie settings after load and normalize.
type Config struct {
	LogFile             string
	PIDFile             string
	PromptPosition      string
	Limit               int
	TTL                 int
	Keep                int
	Threshold           int
	MinSearchMatches    int
	PreviewWidthPercent int
	PreviewMaxLines     int
	Verbose             bool
	ExactMatchOnly      bool
	PreviewLineWrap     bool
}

// Parse builds Config from a populated viper instance (after ReadConfig).
func Parse(v *viper.Viper) *Config {
	c := &Config{
		LogFile:             v.GetString(LogFile),
		PIDFile:             v.GetString(PIDFile),
		PromptPosition:      v.GetString(PromptPosition),
		Limit:               v.GetInt(Limit),
		TTL:                 v.GetInt(TTL),
		Keep:                v.GetInt(Keep),
		Threshold:           v.GetInt(Threshold),
		MinSearchMatches:    v.GetInt(MinSearchMatches),
		PreviewWidthPercent: v.GetInt(PreviewWidthPercent),
		PreviewMaxLines:     v.GetInt(PreviewMaxLines),
		Verbose:             v.GetBool(Verbose),
		ExactMatchOnly:      v.GetBool(ExactMatchOnly),
		PreviewLineWrap:     v.GetBool(PreviewLineWrap),
	}
	c.normalize()
	return c
}

func (c *Config) normalize() {
	warn := func(string, ...any) {}
	if c.Verbose {
		warn = func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "config: "+format, args...)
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
		{PreviewMaxLines, &c.PreviewMaxLines, DefaultPreviewMaxLines},
	} {
		if *n.val < 0 {
			warn("%s %d is negative, using %d\n", n.name, *n.val, n.def)
			*n.val = n.def
		}
	}

	if c.MinSearchMatches < 1 {
		warn("%s %d is below 1, using %d\n", MinSearchMatches, c.MinSearchMatches, DefaultMinSearchMatches)
		c.MinSearchMatches = DefaultMinSearchMatches
	}
	if c.PreviewWidthPercent < 1 || c.PreviewWidthPercent > 99 {
		warn("%s %d outside 1-99, using %d\n", PreviewWidthPercent, c.PreviewWidthPercent, DefaultPreviewWidthPercent)
		c.PreviewWidthPercent = DefaultPreviewWidthPercent
	}

	pos := strings.ToLower(strings.TrimSpace(c.PromptPosition))
	if pos != PromptTop && pos != PromptBottom {
		if c.PromptPosition != "" {
			warn("%s %q invalid, using %q\n", PromptPosition, c.PromptPosition, DefaultPromptPosition)
		}
		pos = DefaultPromptPosition
	}
	c.PromptPosition = pos

	c.resolvePaths()
}
