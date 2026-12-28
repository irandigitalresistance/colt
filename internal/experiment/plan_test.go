package experiment

import "testing"

func TestFiveRepeatTwoDirectionMatrix(t *testing.T) {
	p, err := Build("coverage", []string{"client-a-north", "client-b-south"}, []string{"path-loss"}, 5)
	if err != nil || len(p.Trials) != 40 {
		t.Fatalf("expected 40 planned trials; got %d: %v", len(p.Trials), err)
	}
	names := make(map[string]bool)
	for _, row := range p.Trials {
		if names[row.ID] || row.Primary == row.Alternate || row.Provider == "" || row.Location == "" {
			t.Fatalf("invalid trial: %+v", row)
		}
		names[row.ID] = true
	}
}
