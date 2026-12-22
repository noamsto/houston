package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/speech"
)

const speechWindow = 100

// maxSpeechTextHeader keeps the response headers within what proxies accept; a
// part's text past it is left out and the client highlights nothing.
const maxSpeechTextHeader = 8000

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
// narrator.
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
	l := &speechLog{run: r.PathValue("id")}
	start := time.Now()
	sw := &speechStatus{ResponseWriter: w}
	w = sw
	defer func() {
		l.status = sw.code
		l.emit(start)
	}()

	if s.speech == nil {
		http.Error(w, "narration not configured", http.StatusNotFound)
		return
	}
	run, src, ok := s.chatRun(w, r)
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
		l.part = part
	}

	// ChatPage serves at most speechWindow updates, so the updates before seq
	// (which show whether it starts a message) and those from seq on are two
	// pages. src is the run's own source — its thread for a super crew — so a
	// message from a session this one replaced is spoken on the global axis.
	older, err := src.ChatPage(run.Session, seq, speechWindow)
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}
	newer, err := src.ChatPage(run.Session, seq+speechWindow, speechWindow)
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
	l.runes = utf8.RuneCountInString(text)

	clip, err := s.speech.Clip(r.Context(), text, part, r.Header.Get("If-None-Match"))
	if err != nil {
		s.speechFailed(w, r, run.ID, err)
		return
	}
	l.addClip(clip)
	h := w.Header()
	h.Set("ETag", clip.ETag)
	h.Set("Cache-Control", "private, no-cache")
	if text := url.PathEscape(clip.Text); len(text) <= maxSpeechTextHeader {
		h.Set("X-Houston-Speech-Text", text)
	}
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

// speechStatus records the status the handler wrote, so the narration log can
// report the code a shared helper (chatRun, chatFailed, speechFailed) chose.
type speechStatus struct {
	http.ResponseWriter
	code int
}

func (s *speechStatus) WriteHeader(code int) {
	if s.code == 0 {
		s.code = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *speechStatus) Write(p []byte) (int, error) {
	if s.code == 0 {
		s.code = http.StatusOK
	}
	return s.ResponseWriter.Write(p)
}

// speechLog accumulates one narration request's stages for a single slog.Info
// call. It carries counts and durations only: the message text, the spoken
// text, the prompt and the key never reach it. A zero status means no response
// was written (the client went away).
type speechLog struct {
	run, cache                               string
	part, parts, runes, bytes, status        int
	truncated                                bool
	split, wait, model, decode, store, evict time.Duration
}

// addClip records the served clip's times. A 304 has no clip to read or make,
// so its line says not-modified instead of a hit/miss/shared outcome.
func (l *speechLog) addClip(clip speech.Clip) {
	l.parts = clip.Parts
	l.truncated = clip.Truncated
	l.bytes = len(clip.WAV)
	l.cache = clip.Timing.Cache
	if clip.NotModified {
		l.cache = "not-modified"
	}
	l.split = clip.Timing.Split
	l.wait = clip.Timing.Wait
	l.model = clip.Timing.Model
	l.decode = clip.Timing.Decode
	l.store = clip.Timing.Store
	l.evict = clip.Timing.Evict
}

func (l *speechLog) emit(start time.Time) {
	cache := l.cache
	if cache == "" {
		cache = "none" // no clip was read or made
	}
	slog.Info("narration clip",
		"run", l.run, "part", l.part, "parts", l.parts, "truncated", l.truncated,
		"runes", l.runes, "bytes", l.bytes, "cache", cache,
		"split", l.split, "wait", l.wait, "model", l.model, "decode", l.decode,
		"store", l.store, "evict", l.evict, "total", time.Since(start), "status", l.status,
	)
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
