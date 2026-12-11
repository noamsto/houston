package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/speech"
)

// ModeProbe looks for dispatch and crew on the PATH dispatch itself gets: the
// tmux server's global PATH ahead of houston's own.
func ModeProbe() mode.Probe {
	return mode.Probe{
		ServerPath: func(ctx context.Context) (string, error) { return serverGlobalPath(ctx, execTmux) },
		OwnPath:    os.Getenv("PATH"),
		Executable: mode.OnPath,
	}
}

func (s *Server) handleMode(w http.ResponseWriter, _ *http.Request) {
	m := mode.Dispatcher
	if s.mode == mode.Tmux {
		m = mode.Tmux
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Mode      mode.Mode `json:"mode"`
		SuperName string    `json:"super_name"`
	}{m, s.superName})
}

const maxSuperNameRunes = 32

// CheckSuperName trims the super agent's display name and rejects one the UI
// and the dictation prompt cannot carry safely.
func CheckSuperName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("super name: empty")
	}
	if utf8.RuneCountInString(name) > maxSuperNameRunes {
		return "", errors.New("super name: longer than 32 characters")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("super name: contains a control character")
	}
	return name, nil
}

// CheckVoiceGender resolves the grammatical gender Talk stamps on a dictated
// message: "f" or "m" when the flag names one, else the gender of the Gemini
// prebuilt voice it speaks in, "" when that voice is not one houston knows.
func CheckVoiceGender(flag, voice string) (string, error) {
	switch {
	case flag == "f" || flag == "m":
		return flag, nil
	case strings.TrimSpace(flag) == "":
		return speech.VoiceGender(voice), nil
	default:
		return "", errors.New("voice gender: want f, m, or empty")
	}
}
