package agents

import "testing"

func TestLastTurnNumberSurvivesGapsAndReordering(t *testing.T) {
	s := new(SessionWithTurns)
	if s.LastTurnNumber() != 0 {
		t.Fatal("empty session must begin at one")
	}
	s.Turns = []AgentSessionTurnReadModel{{TurnNumber: 3}, {TurnNumber: 1}}
	if got := s.LastTurnNumber(); got != 3 {
		t.Fatalf("last turn = %d, want 3", got)
	}
}
