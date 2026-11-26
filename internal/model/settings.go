package model

import (
	"errors"
	"fmt"
	"slices"
)

// AgentSettings are the agent's options, set on the Settings page. Each
// part of the agent reads them as it works, so a change applies from its
// next step, with no restart.
type AgentSettings struct {
	Paused            bool   `json:"paused"`            // no checks or updates of its own; updates a person starts still run
	CheckHours        int    `json:"checkHours"`        // hours between checks of every source: 1, 3, 6, 12 or 24
	ReaderModel       string `json:"readerModel"`       // the Claude model that reads release notes
	FixModel          string `json:"fixModel"`          // the Claude model that drafts fixes
	FixTurns          int    `json:"fixTurns"`          // the most turns a fix may take, 10 to 80
	JevModel          string `json:"jevModel"`          // the Jev model that judges: jev-latest or jev-preview
	SurePercent       int    `json:"surePercent"`       // a verdict or reachability less sure than this waits for a person, 50 to 95
	SourcePercent     int    `json:"sourcePercent"`     // a source at least this likely official is watched, 50 to 95
	MeaningSearch     bool   `json:"meaningSearch"`     // search the code by meaning for changes no line names, when Pinecone is connected
	MeaningPercent    int    `json:"meaningPercent"`    // code found by meaning is what changed when Jev is this sure, 50 to 95
	AutoKinds         []Kind `json:"autoKinds"`         // the kinds of update Auto-update applies on its own
	FailurePauseHours int    `json:"failurePauseHours"` // how long an app's Auto-update waits after a failed update, 0 to 24
	TestMinutes       int    `json:"testMinutes"`       // how long one test job may run, 5 to 60
	DeployAfterMerge  bool   `json:"deployAfterMerge"`  // deploy an app linked to Fly.io once Auto-update merges
}

// ClaudeModels are the Claude models the agent may use, as offered.
var ClaudeModels = []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "claude-fable-5-2"}

// JevModels are the Jev models the agent may judge with.
var JevModels = []string{"jev-latest", "jev-preview"}

// CheckHours lists the intervals between checks the agent offers.
var CheckHours = []int{1, 3, 6, 12, 24}

// DefaultAgentSettings is how the agent works until someone changes it.
func DefaultAgentSettings() AgentSettings {
	return AgentSettings{
		CheckHours:        1,
		ReaderModel:       "claude-haiku-5-5",
		FixModel:          "claude-opus-5-5",
		FixTurns:          40,
		JevModel:          "jev-latest",
		SurePercent:       67,
		SourcePercent:     70,
		MeaningSearch:     true,
		MeaningPercent:    70,
		AutoKinds:         slices.Clone(Kinds),
		FailurePauseHours: 1,
		TestMinutes:       15,
		DeployAfterMerge:  true,
	}
}

// Valid reports the first option out of its range.
func (s AgentSettings) Valid() error {
	switch {
	case !slices.Contains(CheckHours, s.CheckHours):
		return fmt.Errorf("checks run every 1, 3, 6, 12 or 24 hours, not %d", s.CheckHours)
	case !slices.Contains(ClaudeModels, s.ReaderModel):
		return fmt.Errorf("unknown model to read with: %q", s.ReaderModel)
	case !slices.Contains(ClaudeModels, s.FixModel):
		return fmt.Errorf("unknown model to fix with: %q", s.FixModel)
	case s.FixTurns < 10 || s.FixTurns > 80:
		return errors.New("a fix takes 10 to 80 turns")
	case !slices.Contains(JevModels, s.JevModel):
		return fmt.Errorf("unknown Jev model: %q", s.JevModel)
	case s.SurePercent < 50 || s.SurePercent > 95:
		return errors.New("how sure a verdict must be is 50% to 95%")
	case s.SourcePercent < 50 || s.SourcePercent > 95:
		return errors.New("how likely a source must be official is 50% to 95%")
	case s.MeaningPercent < 50 || s.MeaningPercent > 95:
		return errors.New("how sure Jev must be of code found by meaning is 50% to 95%")
	case s.FailurePauseHours < 0 || s.FailurePauseHours > 24:
		return errors.New("the wait after a failure is 0 to 24 hours")
	case s.TestMinutes < 5 || s.TestMinutes > 60:
		return errors.New("a test job runs 5 to 60 minutes")
	}
	for _, k := range s.AutoKinds {
		if !k.Valid() {
			return fmt.Errorf("unknown kind of update: %q", k)
		}
	}
	return nil
}
