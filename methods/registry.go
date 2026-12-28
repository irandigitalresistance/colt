// Package methods describes supported observations and standard fixture paths.
package methods

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"slices"
)

//go:embed */manifest.json
var definitions embed.FS

type Method struct {
	ID         string   `json:"id"`
	Role       string   `json:"role"`
	Protocol   string   `json:"protocol"`
	Port       uint16   `json:"port,omitempty"`
	Directions []string `json:"directions"`
	Evidence   string   `json:"evidence"`
}

var definitionsByID, paths = load()

func load() (map[string]Method, []Method) {
	entries, err := definitions.ReadDir(".")
	if err != nil {
		panic(err)
	}
	out, usedPorts := make(map[string]Method), make(map[uint16]bool)
	var transferPaths []Method
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := definitions.ReadFile(path.Join(entry.Name(), "manifest.json"))
		if err != nil {
			panic(err)
		}
		var method Method
		if err := json.Unmarshal(raw, &method); err != nil || method.ID != entry.Name() || method.Evidence == "" {
			panic(fmt.Sprintf("invalid method manifest %s: %v", entry.Name(), err))
		}
		if method.Role == "transfer" {
			if (method.Protocol != "HTTP/1.1" && method.Protocol != "HTTP/2.0") ||
				method.Port == 0 || usedPorts[method.Port] || !slices.Equal(method.Directions, []string{"upload", "download"}) {
				panic(fmt.Sprintf("invalid standard HTTPS path in %s", entry.Name()))
			}
			usedPorts[method.Port] = true
			transferPaths = append(transferPaths, method)
		} else if method.Role != "supporting" || method.Port != 0 || len(method.Directions) != 0 {
			panic(fmt.Sprintf("invalid supporting observation in %s", entry.Name()))
		}
		out[method.ID] = method
	}
	return out, transferPaths
}

func ByID(id string) (Method, bool) {
	m, ok := definitionsByID[id]
	m.Directions = slices.Clone(m.Directions)
	return m, ok
}

func Paths() []Method {
	result := make([]Method, 0, len(paths))
	for _, path := range paths {
		m, _ := ByID(path.ID)
		result = append(result, m)
	}
	return result
}

func IsPath(id string) bool { return definitionsByID[id].Role == "transfer" }

func ValidCondition(label string) bool {
	switch label {
	case "baseline", "path-loss", "dns", "ip", "http", "https", "regional", "shutdown",
		"bandwidth", "loss", "latency", "client-restart", "server-restart", "both-restart":
		return true
	}
	return false
}
