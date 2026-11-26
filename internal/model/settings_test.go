package model

import "testing"

func TestAgentSettingsKeepToTheirRanges(t *testing.T) {
	if err := DefaultAgentSettings().Valid(); err != nil {
		t.Fatalf("defaults are not valid: %v", err)
	}
	for name, change := range map[string]func(*AgentSettings){
		"check every 2 hours": func(s *AgentSettings) { s.CheckHours = 2 },
		"a made-up model":     func(s *AgentSettings) { s.FixModel = "gpt-4" },
		"5 turns":             func(s *AgentSettings) { s.FixTurns = 5 },
		"sure at 99%":         func(s *AgentSettings) { s.SurePercent = 99 },
		"meaning at 40%":      func(s *AgentSettings) { s.MeaningPercent = 40 },
		"a made-up kind":      func(s *AgentSettings) { s.AutoKinds = []Kind{"everything"} },
		"tests for 2 hours":   func(s *AgentSettings) { s.TestMinutes = 120 },
	} {
		s := DefaultAgentSettings()
		change(&s)
		if s.Valid() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
