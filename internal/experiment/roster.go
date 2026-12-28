package experiment

import (
	_ "embed"
	"encoding/json"
	"regexp"
)

//go:embed roster.json
var rosterData []byte

var registryProvider = regexp.MustCompile("^as[0-9]{1,10}$")

var roster = func() struct {
	Providers map[string]string `json:"providers"`
	Locations map[string]string `json:"locations"`
} {
	result := struct {
		Providers map[string]string `json:"providers"`
		Locations map[string]string `json:"locations"`
	}{}
	if err := json.Unmarshal(rosterData, &result); err != nil {
		panic(err)
	}
	return result
}()

func PublicRosterLabels(provider, location string) (string, string) {
	name := roster.Providers[provider]
	if name == "" && registryProvider.MatchString(provider) {
		name = "Registry entry AS" + provider[2:]
	}
	return name, roster.Locations[location]
}
