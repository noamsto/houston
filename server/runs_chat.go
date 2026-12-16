package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/runs"
)

const (
	chatPingInterval  = 25 * time.Second
	chatCheckInterval = 2 * time.Second

	// maxChatToolText caps each of a tool detail's output, oldText and
	// newText, so one huge Read or Write result can't balloon the response.
	// An input over it (a Write's carries the whole file) is omitted rather
	// than cut, since a cut would no longer be JSON.
	maxChatToolText = 16 << 10

	// chatStartPage is how far back a cursorless stream starts when the
	// ring no longer holds seq 1: the newest page the hub will serve.
	chatStartPage = 100
)

// chatSource is what the chat routes need from the hub.
type chatSource interface {
	ChatPage(sessionID string, before uint64, limit int) (hub.ChatPage, error)
	ChatSince(sessionID, epoch string, after uint64) ([]chat.Update, bool, error)
	ChatEpoch(sessionID string) (string, error)
	ChatSubscribe(sessionID string) (<-chan struct{}, func(), error)
	ChatTool(sessionID, toolCallID string) (*chat.Update, error)
	ChatPath(sessionID string) (string, error)
}

// chatRun resolves a run to the chat source that serves it and the session the
// source reads, writing the refusal itself when there is none. A super crew's chat
// is its thread and every other run's is the hub; a thread that cannot be built
// degrades to the hub, so the owner's chat view never fails because the chain could
// not be read.
func (s *Server) chatRun(w http.ResponseWriter, r *http.Request) (runs.Run, chatSource, bool) {
	id := r.PathValue("id")
	if s.runs == nil {
		chatRefusal(w, id, http.StatusServiceUnavailable, "run registry not started")
		return runs.Run{}, nil, false
	}
	run, ok := s.findRun(id)
	if !ok {
		chatRefusal(w, id, http.StatusNotFound, "no such run")
		return runs.Run{}, nil, false
	}
	if run.Session == "" || s.chat == nil {
		chatRefusal(w, id, http.StatusNotFound, "no chat")
		return runs.Run{}, nil, false
	}
	return run, s.chatSourceFor(run), true
}

func (s *Server) chatSourceFor(run runs.Run) chatSource {
	crewID := s.threadCrew(run)
	if crewID == "" {
		return s.chat
	}
	thread, shape, err := buildThread(s.chat, run.Session, crewID, run.Agent)
	if err == nil && thread != nil {
		return thread
	}
	if err == nil && shape.scanned && !shape.prompt {
		// The pre-prompt window of a handoff: the live transcript holds its bookkeeping
		// lines but not the prompt yet. Not a degradation, so nothing is logged and the
		// once-per-run guard is left for a real outcome — and a live transcript that can
		// never be read is not this window, the scan answers it as err.
		return s.chat
	}
	// segments counts every transcript the scan found in the chain, the live session
	// included, so 0 is "nothing was scanned" and 1 is always a real chain.
	segments, matched := 0, 0
	if err == nil && shape.scanned {
		segments, matched = shape.older+1, shape.older
	}
	// One line per run id per process, at a level the default shows: a poll must not
	// flood the log, and drift in an engine's prompt or transcript directory must
	// still surface.
	superChainLoggedOnce(run.ID, crewID, segments, matched, err)
	return s.chat
}

// threadCrew is the crew id whose chain serves run's chat, or "" when the run is no
// super crew's. The crew layer's record names it, but that record lags a handoff (a
// replaced process drops it at once and the next listing is up to superRecheck away),
// and the new session would read as a plain run, with no earlier messages, for that
// long. A super pane, or a session that replaced another on its pane, names its crew
// itself in its opening handoff turn, so that turn stands in until the record is back.
func (s *Server) threadCrew(run runs.Run) string {
	if isSuperChatRun(run) {
		return run.Crew.Name
	}
	if run.Session == "" || s.chat == nil || (!run.SuperPane && run.ContinuedFrom == "") {
		return ""
	}
	reader := chat.For(run.Agent)
	if reader == nil {
		return ""
	}
	path, err := s.chat.ChatPath(run.Session)
	if err != nil {
		return ""
	}
	epoch, err := s.chat.ChatEpoch(run.Session)
	if err != nil {
		return ""
	}
	live, ok, err := classifyLiveChainFile(reader, path, epoch)
	if err != nil || !ok {
		return ""
	}
	return live.crew
}

// isSuperChatRun reports whether run is the super agent's own: the crew layer's
// pid-verified super record, plus the hooks layer's live engine session.
func isSuperChatRun(run runs.Run) bool {
	return run.Crew != nil && run.Crew.Super && run.Crew.Name != "" && run.Session != ""
}

// superChainLogged holds the run ids whose chain degradation was already logged in
// this process. Package-level because the line is about one chain, not one server
// instance, and the tests compose servers freely.
var superChainLogged sync.Map

// superChainLoggedOnce emits the degradation line — counts, the crew id and the
// reason a chain could not be listed, never transcript or prompt text — the first
// time a run's chain resolves to the plain hub. segments is older + 1, so 1 for the
// live session alone and 0 when nothing was scanned; the transient "the live prompt
// has not landed yet" decline never reaches this line (see chatSourceFor).
func superChainLoggedOnce(runID, crewID string, segments, matched int, err error) {
	if _, seen := superChainLogged.LoadOrStore(runID, struct{}{}); seen {
		return
	}
	detail := ""
	if err != nil {
		detail = err.Error()
	}
	slog.Info("super chat chain", "run", runID, "crew", crewID, "segments", segments, "matched", matched, "err", detail)
}

func chatRefusal(w http.ResponseWriter, id string, code int, detail string) {
	slog.Info("run chat refused", "id", id, "status", code, "outcome", detail)
	http.Error(w, detail, code)
}

// chatFailed writes the response for an error from the chat source.
func chatFailed(w http.ResponseWriter, id string, err error) {
	if errors.Is(err, hub.ErrNoChat) {
		chatRefusal(w, id, http.StatusNotFound, "no chat")
		return
	}
	slog.Warn("run chat failed", "id", id, "err", err)
	http.Error(w, "chat unavailable", http.StatusInternalServerError)
}

// handleRunChat returns one page of a run's chat, oldest first.
//
//	GET /api/runs/{id}/chat?before=<seq>&limit=<n> → hub.ChatPage
func (s *Server) handleRunChat(w http.ResponseWriter, r *http.Request) {
	run, src, ok := s.chatRun(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var before uint64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			chatRefusal(w, run.ID, http.StatusBadRequest, "bad before")
			return
		}
		before = n
	}
	var limit int
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			chatRefusal(w, run.ID, http.StatusBadRequest, "bad limit")
			return
		}
		limit = n
	}

	page, err := src.ChatPage(run.Session, before, limit)
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

// parseChatCursor splits "<epoch>.<seq>" on its last dot.
func parseChatCursor(c string) (string, uint64, bool) {
	i := strings.LastIndexByte(c, '.')
	if i <= 0 {
		return "", 0, false
	}
	seq, err := strconv.ParseUint(c[i+1:], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return c[:i], seq, true
}

// chatStart is where a cursorless stream begins: the whole ring when it
// still starts at seq 1, else the newest page, so the client never gets a
// batch it can't place after an older one it lacks.
//
// It asks the run's own source, never the process-wide hub: a super crew's thread
// answers under its own epoch and global seq axis, and a cursorless check against
// the hub would hand it an epoch every later pull mismatches.
func chatStart(src chatSource, sessionID string) (string, uint64, error) {
	epoch, err := src.ChatEpoch(sessionID)
	if err != nil {
		return "", 0, err
	}
	if _, ok, err := src.ChatSince(sessionID, epoch, 0); err != nil || ok {
		return epoch, 0, err
	}
	page, err := src.ChatPage(sessionID, 0, chatStartPage)
	if err != nil || len(page.Updates) == 0 {
		return page.Epoch, 0, err
	}
	return page.Epoch, page.Updates[0].Seq - 1, nil
}

// handleRunChatStream emits a run's chat updates over SSE, resuming after
// the cursor. Each batch's id is the cursor to resume after it; "reset"
// means the cursor can no longer be served and ends the stream.
//
//	GET /api/runs/{id}/chat/stream?after=<epoch>.<seq> → text/event-stream
func (s *Server) handleRunChatStream(w http.ResponseWriter, r *http.Request) {
	run, src, ok := s.chatRun(w, r)
	if !ok {
		return
	}
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("after")
	}
	var epoch string
	var after uint64
	if cursor != "" {
		if epoch, after, ok = parseChatCursor(cursor); !ok {
			chatRefusal(w, run.ID, http.StatusBadRequest, "malformed cursor")
			return
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	// Subscribe before the first read, so an append in between signals the
	// channel instead of being missed.
	notify, unsubscribe, err := src.ChatSubscribe(run.Session)
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}
	defer unsubscribe()
	if cursor == "" {
		if epoch, after, err = chatStart(src, run.Session); err != nil {
			chatFailed(w, run.ID, err)
			return
		}
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	reset := func() {
		fmt.Fprint(w, "event: reset\ndata: {}\n\n")
		flusher.Flush()
	}
	// pull sends everything after the cursor; false ends the stream. The
	// connect's first pull always sends an event, even an empty one, so the
	// client can tell the catch-up batch from the live ticks that follow.
	pull := func(first bool) bool {
		ups, ok, err := src.ChatSince(run.Session, epoch, after)
		if err != nil && !errors.Is(err, hub.ErrNoChat) {
			slog.Warn("run chat stream", "id", run.ID, "err", err)
		}
		if err != nil || !ok {
			reset()
			return false
		}
		if len(ups) == 0 && !first {
			return true
		}
		if ups == nil {
			ups = []chat.Update{}
		}
		b, err := json.Marshal(ups)
		if err != nil {
			slog.Warn("run chat stream marshal", "id", run.ID, "err", err)
			return false
		}
		last := after
		if len(ups) > 0 {
			last = ups[len(ups)-1].Seq
		}
		if _, err := fmt.Fprintf(w, "id: %s.%d\nevent: updates\ndata: %s\n\n", epoch, last, b); err != nil {
			return false
		}
		flusher.Flush()
		after = last
		return true
	}

	if !pull(true) {
		return
	}
	// Commit the headers even when there was nothing to send yet.
	flusher.Flush()

	ping := time.NewTicker(orDefault(s.chatPing, chatPingInterval))
	defer ping.Stop()
	check := time.NewTicker(orDefault(s.chatCheck, chatCheckInterval))
	defer check.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-notify:
			if !ok {
				reset()
				return
			}
			if !pull(false) {
				return
			}
		case <-check.C:
			// A new session on the run, or a restart the source never signalled, both
			// invalidate the cursor.
			cur, ok := s.findRun(run.ID)
			if !ok || cur.Session != run.Session {
				reset()
				return
			}
			// Re-resolve the source for this tick instead of trusting the one pinned at
			// connect, because a super crew's source changes shape under a live stream.
			// Right after a handoff the new live transcript holds only bookkeeping lines,
			// so the chat resolves to the hub while the run's Session is already the new
			// one and the hub's epoch is the one the client may hold: neither check above
			// fires, and the tab would keep the hub for the stream's whole life.
			//
			// The cost is one chain scan per tick per open stream: one os.ReadDir of the
			// live session's project directory, per *.jsonl in it one os.Stat and a
			// memoized canonical path (the symlink walk runs once per spelling per
			// process), a first-line hash for a file the head cache answers, and one hub
			// page for the live segment's count. A run with no crew record that is a super pane or has a
			// predecessor also pays ChatPath, ChatEpoch and the live-turn cache lookup (a
			// decode per tick until its first user turn lands); any other run pays a mode check.
			if e, err := s.chatSourceFor(cur).ChatEpoch(cur.Session); err != nil || e != epoch {
				reset()
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, "event: ping\ndata: \n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

type chatToolDetail struct {
	ToolCallID   string          `json:"toolCallId"`
	Name         string          `json:"name"`
	Title        string          `json:"title"`
	Kind         string          `json:"kind"`
	Status       string          `json:"status"`
	Input        json.RawMessage `json:"input,omitempty"`
	Output       string          `json:"output"`
	Truncated    bool            `json:"truncated"`
	InputOmitted bool            `json:"inputOmitted,omitempty"`
	Diff         *chatToolDiff   `json:"diff,omitempty"`
}

type chatToolDiff struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// handleRunChatTool returns one tool call's input and result.
//
//	GET /api/runs/{id}/chat/tool/{callId} → chatToolDetail
func (s *Server) handleRunChatTool(w http.ResponseWriter, r *http.Request) {
	run, src, ok := s.chatRun(w, r)
	if !ok {
		return
	}
	u, err := src.ChatTool(run.Session, r.PathValue("callId"))
	if errors.Is(err, chat.ErrToolNotFound) {
		chatRefusal(w, run.ID, http.StatusNotFound, "no such tool call")
		return
	}
	if err != nil {
		chatFailed(w, run.ID, err)
		return
	}

	d := chatToolDetail{
		ToolCallID: u.ToolCallID,
		Title:      u.Title,
		Kind:       u.Kind,
		Status:     u.Status,
	}
	if len(u.RawInput) > maxChatToolText {
		d.InputOmitted = true
	} else {
		d.Input = u.RawInput
	}
	d.Name, _ = u.Meta["tool"].(string)
	capText := func(s string) string {
		if len(s) <= maxChatToolText {
			return s
		}
		d.Truncated = true
		cut := maxChatToolText
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	var out []string
	for _, c := range u.Content {
		switch {
		case c.Type == "diff" && d.Diff == nil:
			d.Diff = &chatToolDiff{Path: c.Path, OldText: capText(c.OldText), NewText: capText(c.NewText)}
		case c.Content != nil && c.Content.Type == "text":
			out = append(out, c.Content.Text)
		}
	}
	d.Output = capText(strings.Join(out, "\n"))

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}
