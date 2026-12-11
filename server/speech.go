package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/speech"
)

const speechWindow = 100

// foldAssistantMessage returns the text of the assistant message whose first
// chunk has the given seq; a later chunk of a message is not a start. updates
// must reach back far enough to show what precedes seq. It must stay in step
// with buildItems in ui/src/fleet/chatModel.ts; testdata/chat_fold.json pins
// both.
func foldAssistantMessage(updates []chat.Update, seq uint64) (string, bool) {
	start := -1
	for i, u := range updates {
		if u.Seq == seq {
			start = i
			break
		}
	}
	if start < 0 || updates[start].SessionUpdate != "agent_message_chunk" {
		return "", false
	}
	id := messageID(updates[start])
	text := chunkText(updates[start])
	if id == "" {
		return text, true
	}
	if continuesMessage(updates[:start], id) {
		return "", false
	}
	for _, u := range updates[start+1:] {
		switch u.SessionUpdate {
		case "user_message_chunk", "tool_call":
			return text, true
		case "agent_message_chunk":
			if messageID(u) != id {
				return text, true
			}
			text += "\n\n" + chunkText(u)
		}
	}
	return text, true
}

// continuesMessage reports whether the chunk that follows before, with message
// id id, extends the assistant message the nearest chunk or boundary before it
// belongs to.
func continuesMessage(before []chat.Update, id string) bool {
	for i := len(before) - 1; i >= 0; i-- {
		switch before[i].SessionUpdate {
		case "user_message_chunk", "tool_call":
			return false
		case "agent_message_chunk":
			return messageID(before[i]) == id
		}
	}
	return false
}

func messageID(u chat.Update) string {
	id, _ := u.Meta["messageId"].(string)
	return id
}

func chunkText(u chat.Update) string {
	var b strings.Builder
	for _, c := range u.Content {
		if c.Type == "content" && c.Content != nil {
			b.WriteString(c.Content.Text)
		}
	}
	return b.String()
}

// handleSpeechInfo reports whether narration is configured and which
// grammatical gender its voice speaks in. The gender is empty when there is no
// narrator: an unknown voice would otherwise stamp every Talk message with a
// gender nothing speaks.
//
//	GET /api/speech → {"enabled": bool, "voice_gender": "f"|"m"|""}
func (s *Server) handleSpeechInfo(w http.ResponseWriter, _ *http.Request) {
	gender := ""
	if s.speech != nil {
		gender = s.voiceGender
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"enabled": s.speech != nil, "voice_gender": gender})
}

// handleRunChatSpeech speaks one part of an assistant message named by its
// first chunk, never client text.
//
//	GET /api/runs/{id}/chat/speech?epoch=<epoch>&seq=<seq>&part=<n> → audio/wav
func (s *Server) handleRunChatSpeech(w http.ResponseWriter, r *http.Request) {
	if s.speech == nil {
		http.Error(w, "narration not configured", http.StatusNotFound)
		return
	}
	run, ok := s.chatRun(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	seq, err := strconv.ParseUint(q.Get("seq"), 10, 64)
	if err != nil || seq < 1 || seq > math.MaxUint64-speechWindow {
		chatRefusal(w, run.ID, http.StatusBadRequest, "bad seq")
		return
	}
	part := 0
	if v := q.Get("part"); v != "" {
		if part, err = strconv.Atoi(v); err != nil || part < 0 {
			chatRefusal(w, run.ID, http.StatusBadRequest, "bad part")
			return
		}
	}

	// ChatPage serves at most speechWindow updates, so the updates before seq
	// (which show whether it starts a message) and those from seq on are two pages.
	older, err := s.chat.ChatPage(run.Session, seq, speechWindow)
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}
	newer, err := s.chat.ChatPage(run.Session, seq+speechWindow, speechWindow)
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}
	if older.Epoch != q.Get("epoch") || newer.Epoch != older.Epoch {
		chatRefusal(w, run.ID, http.StatusConflict, "chat restarted")
		return
	}
	// A short chat clamps the newer page's start below seq: keep each update once.
	updates := older.Updates
	for _, u := range newer.Updates {
		if u.Seq >= seq {
			updates = append(updates, u)
		}
	}
	text, ok := foldAssistantMessage(updates, seq)
	if !ok {
		chatRefusal(w, run.ID, http.StatusNotFound, "no such message")
		return
	}

	clip, err := s.speech.Clip(r.Context(), text, part, r.Header.Get("If-None-Match"))
	if err != nil {
		s.speechFailed(w, r, run.ID, err)
		return
	}
	h := w.Header()
	h.Set("ETag", clip.ETag)
	h.Set("Cache-Control", "private, no-cache")
	if clip.NotModified {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "audio/wav")
	h.Set("Content-Length", strconv.Itoa(len(clip.WAV)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Houston-Speech-Parts", strconv.Itoa(clip.Parts))
	h.Set("X-Houston-Speech-Truncated", map[bool]string{false: "0", true: "1"}[clip.Truncated])
	_, _ = w.Write(clip.WAV)
}

// speechFailed writes the response for a narration error. It logs the run and
// the status only: the text, the upstream message and the key stay out.
func (s *Server) speechFailed(w http.ResponseWriter, r *http.Request, id string, err error) {
	if r.Context().Err() != nil {
		return
	}
	status, msg := http.StatusBadGateway, "narration failed"
	var ue *speech.UpstreamError
	switch {
	case errors.Is(err, speech.ErrNothingToSay):
		status, msg = http.StatusNotFound, "nothing to say"
	case errors.Is(err, speech.ErrNoSuchPart):
		status, msg = http.StatusBadRequest, "no such part"
	case errors.As(err, &ue):
		status, msg = http.StatusBadGateway, ue.Message
		if ue.Timeout {
			status = http.StatusGatewayTimeout
		}
	case errors.Is(err, context.DeadlineExceeded):
		status, msg = http.StatusGatewayTimeout, "narration timed out"
	}
	slog.Warn("narration failed", "run", id, "status", status)
	http.Error(w, msg, status)
}
