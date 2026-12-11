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
// source reads, writing the refusal itself when there is none.
//
// A super crew's chat is its thread — every handoff's transcript composed into
// one — and every other run's is the hub. A thread that cannot be built degrades
// to the hub for this run: the owner's chat view never fails because the chain
// could not be read.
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

// chatSourceFor resolves the source that serves run's chat: its crew's thread
// when the run is a super crew's own and the chain holds a session before this
// one, the hub otherwise.
func (s *Server) chatSourceFor(run runs.Run) chatSource {
	if !isSuperChatRun(run) {
		return s.chat
	}
	thread, shape, err := buildThread(s.chat, run.Session, run.Crew.Name, run.Agent)
	if err == nil && thread != nil {
		return thread
	}
	if err == nil && shape.scanned && !shape.prompt {
		// A scan ran and the live transcript has no first user turn yet: the window
		// between a handoff writing its bookkeeping lines and the handoff prompt
		// landing. This is not a degradation — the next request builds the thread —
		// so nothing is logged and the once-per-run guard is left for a real outcome.
		// Logging it would be worse than noise: the line would describe this chain as
		// one segment and burn the guard. No `older > 0` condition: a crew's FIRST
		// handoff has no older segment yet, and that most transient window of all is
		// the one that would log the phantom line.
		//
		// A live transcript that can never be read is NOT this window: the scan answers
		// the reader's failure as err, which falls through to the line below.
		return s.chat
	}
	// The chain's shape as the scan found it, so the line describes the real
	// chain even when no thread could be built: segments counts every transcript
	// in it (the older ones plus the live session) and matched the older ones. A
	// scan that could not run at all — the directory cannot be listed or does not
	// exist, no reader for the agent — counts nothing, so a zero is the shape of
	// "nothing was scanned" and one is always a real chain of one live session.
	segments, matched := 0, 0
	if err == nil && shape.scanned {
		segments, matched = shape.older+1, shape.older
	}
	// One line per run id per process: a poll must not flood the log, and the
	// default level must still show drift in either engine's prompt or transcript
	// directory.
	superChainLoggedOnce(run.ID, run.Crew.Name, segments, matched, err)
	return s.chat
}

// isSuperChatRun reports whether run is the super agent's own: the crew layer's
// pid-verified super record names its crew, and the hooks layer names the live
// engine session the chain grows from.
func isSuperChatRun(run runs.Run) bool {
	return run.Crew != nil && run.Crew.Super && run.Crew.Name != "" && run.Session != ""
}

// superChainLogged is the run ids whose chain degradation has already been
// logged in this process. Package-level (no *Server field) because the line is
// about one chain, not one server instance, and the tests compose servers freely.
var superChainLogged sync.Map

// superChainLoggedOnce emits the degradation line — counts, the crew id and the
// reason a chain could not be listed, never transcript or prompt text — the
// first time a run's chain resolves to the plain hub for a real reason: the run
// has no older segment, or the directory could not be classified. segments is
// the number of segments the scan found (older + 1, so 1 for the live session
// alone and 0 when nothing was scanned) and matched the number of older ones. The
// transient "the live prompt has not landed yet" decline never reaches this line;
// see chatSourceFor.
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
// It asks the run's own source, never the process-wide hub: a super crew's
// thread answers the same questions under its own epoch and global seq axis, and
// a cursorless check against the hub would hand it an epoch every later pull
// mismatches.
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
			// A new session on the run, or a restart the source never signalled,
			// both invalidate the cursor. The epoch is the run's own source's: a
			// super crew's thread names its whole chain, so a handoff resets here
			// too.
			cur, ok := s.findRun(run.ID)
			if !ok || cur.Session != run.Session {
				reset()
				return
			}
			// Re-resolve the source for this tick instead of trusting the one pinned
			// at connect: a super crew's source changes shape under a live stream.
			// Right after a handoff the new live transcript holds only bookkeeping
			// lines, so the chat resolves to the hub (buildThread declines until the
			// handoff prompt lands) while the run's Session is already the new one —
			// neither check above fires, and the hub's epoch is the same one the
			// client may already hold, so the tab would keep the hub for the stream's
			// whole life. Comparing the freshly resolved source's epoch with the
			// stream's covers every direction with one test: hub → thread once the
			// prompt lands, thread → hub when the chain loses its older segments, and
			// a chain move inside the thread (a rewritten older segment changes the
			// epoch a fresh build names, so no separate chainMoved probe is needed);
			// an error resolves to a reset, the same fail-closed answer.
			//
			// The cost is one resolution per tick per open stream: the chain scan. That is
			// one os.ReadDir of the live session's project directory, plus — per *.jsonl
			// in it — one os.Stat and one memoized canonical path (the symlink walk is
			// done once per spelling per process, not per tick), plus a first-line hash
			// for a file the head cache answers without a version entry, plus one hub
			// page for the live segment's count. A non-super run pays a mode check.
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
