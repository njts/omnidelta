// Package options holds the agent's settings as they are now, for every
// part of the agent to read as it works. The settings are kept in the
// store; this is the copy in memory, changed with the store.
package options

import (
	"sync/atomic"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// Live is the agent's settings as they are now. The zero Live answers the
// defaults.
type Live struct {
	v atomic.Pointer[model.AgentSettings]
}

// Get returns the settings now.
func (l *Live) Get() model.AgentSettings {
	if l == nil {
		return model.DefaultAgentSettings()
	}
	if s := l.v.Load(); s != nil {
		return *s
	}
	return model.DefaultAgentSettings()
}

// Set replaces the settings; whatever reads them next sees the new ones.
func (l *Live) Set(s model.AgentSettings) { l.v.Store(&s) }

// CheckEvery is the time between checks of every source.
func (l *Live) CheckEvery() time.Duration { return time.Duration(l.Get().CheckHours) * time.Hour }

// TestLimit is how long one test job may run.
func (l *Live) TestLimit() time.Duration { return time.Duration(l.Get().TestMinutes) * time.Minute }

// FailurePause is how long an app's Auto-update waits after a failed update.
func (l *Live) FailurePause() time.Duration {
	return time.Duration(l.Get().FailurePauseHours) * time.Hour
}
