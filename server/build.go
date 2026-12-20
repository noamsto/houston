package server

import (
	"encoding/json"
	"net/http"
	"runtime/debug"
)

// Stamped at link time by the Nix build (-X github.com/noamsto/houston/server.buildRevision=...).
// Left empty, the build falls back to the VCS settings Go embeds, then to "dev".
var (
	buildRevision string
	buildSubject  string
	buildTime     string
)

// DevRevision is what an unstamped build reports; the UI never announces it.
const DevRevision = "dev"

type buildInfo struct {
	Revision string `json:"revision"`
	Subject  string `json:"subject,omitempty"`
	Built    string `json:"built,omitempty"`
}

func currentBuild() buildInfo {
	b := buildInfo{Revision: buildRevision, Subject: buildSubject, Built: buildTime}
	if b.Revision == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, kv := range info.Settings {
				switch kv.Key {
				case "vcs.revision":
					if len(kv.Value) > 7 {
						b.Revision = kv.Value[:7]
					} else {
						b.Revision = kv.Value
					}
				case "vcs.time":
					if b.Built == "" {
						b.Built = kv.Value
					}
				}
			}
		}
	}
	if b.Revision == "" {
		return buildInfo{Revision: DevRevision}
	}
	return b
}

func (s *Server) handleBuild(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(currentBuild())
}
