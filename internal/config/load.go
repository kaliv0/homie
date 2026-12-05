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

	DefaultPromptPosition      = "bottom"
	DefaultMinSearchMatches    = 1
	DefaultPreviewWidthPercent = 50
	DefaultPreviewMaxLines     = 0

	DefaultSensitiveDetect     = true
	DefaultSensitiveAction     = SensitiveActionStoreShort
	DefaultSensitiveTTLSeconds = 30
	MinSensitiveTTLSeconds     = 10
	MaxSensitiveTTLSeconds     = 300

	SensitiveActionStoreShort = "store_short"
	SensitiveActionSkip       = "skip"
)

// Config holds resolved homie settings after load and normalize.
type Config struct {
	LogFile             string
	PIDFile             string
	PromptPosition      string
	SensitiveAction     string
	Limit               int
	TTL                 int
	Keep                int
	Threshold           int
	MinSearchMatches    int
	PreviewWidthPercent int
	PreviewMaxLines     int
	SensitiveTTLSeconds int
	Verbose             bool
	ExactMatchOnly      bool
	PreviewLineWrap     bool
	SensitiveDetect     bool
}

// Parse builds Config from a populated viper instance (after ReadConfig).
func Parse(v *viper.Viper) *Config {
	c := &Config{
		LogFile:             v.GetString(LogFile),
		PIDFile:             v.GetString(PIDFile),
		PromptPosition:      v.GetString(PromptPosition),
		SensitiveAction:     v.GetString(SensitiveAction),
		Limit:               v.GetInt(Limit),
		TTL:                 v.GetInt(TTL),
		Keep:                v.GetInt(Keep),
		Threshold:           v.GetInt(Threshold),
		MinSearchMatches:    v.GetInt(MinSearchMatches),
		PreviewWidthPercent: v.GetInt(PreviewWidthPercent),
		PreviewMaxLines:     v.GetInt(PreviewMaxLines),
		SensitiveTTLSeconds: v.GetInt(SensitiveTTLSeconds),
		Verbose:             v.GetBool(Verbose),
		ExactMatchOnly:      v.GetBool(ExactMatchOnly),
		PreviewLineWrap:     v.GetBool(PreviewLineWrap),
		SensitiveDetect:     v.GetBool(SensitiveDetect),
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
	if pos != "top" && pos != "bottom" {
		if c.PromptPosition != "" {
			warn("%s %q invalid, using %q\n", PromptPosition, c.PromptPosition, DefaultPromptPosition)
		}
		pos = DefaultPromptPosition
	}
	c.PromptPosition = pos

	action := strings.ToLower(strings.TrimSpace(c.SensitiveAction))
	if action != SensitiveActionStoreShort && action != SensitiveActionSkip {
		if c.SensitiveAction != "" {
			warn("%s %q invalid, using %q\n", SensitiveAction, c.SensitiveAction, DefaultSensitiveAction)
		}
		action = DefaultSensitiveAction
	}
	c.SensitiveAction = action

	switch {
	case c.SensitiveTTLSeconds <= 0:
		warn("%s %d invalid, using %d\n", SensitiveTTLSeconds, c.SensitiveTTLSeconds, DefaultSensitiveTTLSeconds)
		c.SensitiveTTLSeconds = DefaultSensitiveTTLSeconds
	case c.SensitiveTTLSeconds < MinSensitiveTTLSeconds:
		warn("%s %d below %d, using %d\n", SensitiveTTLSeconds, c.SensitiveTTLSeconds, MinSensitiveTTLSeconds, MinSensitiveTTLSeconds)
		c.SensitiveTTLSeconds = MinSensitiveTTLSeconds
	case c.SensitiveTTLSeconds > MaxSensitiveTTLSeconds:
		warn("%s %d above %d, using %d\n", SensitiveTTLSeconds, c.SensitiveTTLSeconds, MaxSensitiveTTLSeconds, MaxSensitiveTTLSeconds)
		c.SensitiveTTLSeconds = MaxSensitiveTTLSeconds
	}

	c.resolvePaths()
}
