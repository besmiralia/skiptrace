package overhead

import (
	"math"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
)

// Clock measures preparation time (section 1.5): config, store, planning, hashing — not test runtime.
type Clock struct {
	Start time.Time
}

func NewClock() *Clock {
	return &Clock{Start: time.Now()}
}

func (c *Clock) Elapsed() time.Duration {
	return time.Since(c.Start)
}

type Settings struct {
	MaxPrepare time.Duration
	MaxRatio   float64
	OnExceed   string
	Disabled   bool
}

func SettingsFromConfig(cfg *config.Config, overridePrepare time.Duration, disable bool) Settings {
	maxPrepare := 5 * time.Second
	maxRatio := 0.30
	onExceed := "run-all"
	if cfg.Overhead.MaxPrepare != "" {
		if d, err := time.ParseDuration(cfg.Overhead.MaxPrepare); err == nil {
			maxPrepare = d
		}
	}
	if cfg.Overhead.MaxRatio > 0 {
		maxRatio = cfg.Overhead.MaxRatio
	}
	if cfg.Overhead.OnExceed != "" {
		onExceed = cfg.Overhead.OnExceed
	}
	if overridePrepare > 0 {
		maxPrepare = overridePrepare
	}
	return Settings{
		MaxPrepare: maxPrepare,
		MaxRatio:   maxRatio,
		OnExceed:   onExceed,
		Disabled:   disable,
	}
}

func (s Settings) ComputeLimit(nCommands int, tFullMs int64, knownDurations int) time.Duration {
	if s.Disabled {
		return time.Duration(1<<63 - 1)
	}
	if nCommands == 0 {
		return s.MaxPrepare
	}
	need := int(math.Ceil(0.5 * float64(nCommands)))
	if knownDurations >= need {
		ratioMs := float64(tFullMs) * s.MaxRatio
		if ratioMs <= 0 {
			return s.MaxPrepare
		}
		ratio := time.Duration(ratioMs * float64(time.Millisecond))
		if ratio > s.MaxPrepare {
			return s.MaxPrepare
		}
		return ratio
	}
	return s.MaxPrepare
}

func (s Settings) Exceeded(clock *Clock) bool {
	if s.Disabled {
		return false
	}
	return clock.Elapsed() > s.ComputeLimit(0, 0, 0) // placeholder — caller passes limit
}

func OverBudget(clock *Clock, limit time.Duration, disabled bool) bool {
	if disabled {
		return false
	}
	return clock.Elapsed() > limit
}
