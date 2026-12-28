package experiment

import (
	"errors"
	"fmt"

	"colt/internal/disk"
	"colt/methods"
)

const MaxTrials = 200000

type Trial struct {
	ID        string `json:"id"`
	Client    string `json:"client"`
	Direction string `json:"direction"`
	Condition string `json:"condition"`
	Primary   string `json:"primary"`
	Alternate string `json:"alternate,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Location  string `json:"location,omitempty"`
}

type Plan struct {
	Experiment  string  `json:"experiment"`
	Repetitions int     `json:"repetitions"`
	Trials      []Trial `json:"trials"`
}

func Build(name string, clients, conditions []string, repetitions int) (Plan, error) {
	if !disk.ValidLabel(name) || len(clients) == 0 || len(clients) > 189 ||
		len(conditions) == 0 || repetitions < 1 || repetitions > 1000 {
		return Plan{}, errors.New("invalid experiment name, client count, conditions or repetition count")
	}
	if err := distinct(clients, disk.ValidLabel); err != nil {
		return Plan{}, err
	}
	if err := distinct(conditions, methods.ValidCondition); err != nil {
		return Plan{}, err
	}
	paths := methods.Paths()
	total := len(clients) * len(conditions) * len(paths) * (len(paths) - 1) * 2 * repetitions
	if total > MaxTrials {
		return Plan{}, errors.New("experiment exceeds 200,000 trials; select a smaller set of conditions or clients")
	}
	p := Plan{name, repetitions, make([]Trial, 0, total)}
	for _, condition := range conditions {
		for _, path := range paths {
			for _, alternate := range paths {
				if path.ID == alternate.ID {
					continue
				}
				for _, direction := range []string{"upload", "download"} {
					for repeat := 0; repeat < repetitions; repeat++ {
						for _, client := range clients {
							t := Trial{
								ID: fmt.Sprintf("trial-%06d", len(p.Trials)+1), Client: client,
								Direction: direction, Condition: condition, Primary: path.ID, Alternate: alternate.ID,
							}
							t.Provider, t.Location = BuiltInLocation(client)
							p.Trials = append(p.Trials, t)
						}
					}
				}
			}
		}
	}
	return p, nil
}

func distinct[T comparable](values []T, valid func(T) bool) error {
	seen := make(map[T]bool)
	for _, value := range values {
		if seen[value] || !valid(value) {
			return errors.New("choose distinct valid values")
		}
		seen[value] = true
	}
	return nil
}

func BuiltInLocation(client string) (string, string) {
	for slot, provider := range map[string]string{"a": "mci", "b": "irancell", "c": "shatel"} {
		for _, location := range []string{"north", "central", "south"} {
			if client == "client-"+slot+"-"+location {
				return provider, location
			}
		}
	}
	return "", ""
}
