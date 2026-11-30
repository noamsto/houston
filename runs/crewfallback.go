package runs

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

// The fallback names the crew of a dispatcher that crew's registry no longer
// joins (a handoff that did not re-register). Two independent local sources
// must agree: the bus says branch B belongs to crew C, and the WORKER_TASK.md
// in B's worktree says the same, plus which pane dispatched it. Task text in
// that file is never read.

const (
	taskHeaderFile = "WORKER_TASK.md"
	taskHeaderCap  = 8 << 10
)

// The id shapes dispatch writes (server/dispatch.go dispatchCrewRe, tmux pane ids).
var (
	fallbackCrewRe = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,10}$`)
	fallbackPaneRe = regexp.MustCompile(`^%[0-9]{1,10}$`)
)

// taskHeader is the two fields houston reads from a WORKER_TASK.md header.
// mtime is the file's modification time in unix seconds.
type taskHeader struct {
	crewID, dispatcherPane string
	mtime                  int64
}

// cachedHeader is a header read at one (mtime, size) of its file, successes
// only: a file that is absent or refused is looked at again every tick.
type cachedHeader struct {
	mtimeNano, size int64
	header          taskHeader
}

// parseTaskHeader reads crew_id and dispatcher_pane from the header, which ends
// at the first blank line; every other line is skipped. truncated says buf was
// cut by the size cap, so its last line may be a fragment. The crew id must be
// well formed; the pane id may be absent but not malformed.
func parseTaskHeader(buf []byte, truncated bool) (crewID, pane string, ok bool) {
	text := string(buf)
	if truncated {
		i := strings.LastIndexByte(text, '\n')
		if i < 0 {
			return "", "", false
		}
		text = text[:i+1]
	}
	var hasCrew, hasPane bool
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			break
		}
		if v, found := strings.CutPrefix(line, "crew_id:"); found && !hasCrew {
			crewID, hasCrew = strings.TrimSpace(v), true
		} else if v, found := strings.CutPrefix(line, "dispatcher_pane:"); found && !hasPane {
			pane, hasPane = strings.TrimSpace(v), true
		}
	}
	if !fallbackCrewRe.MatchString(crewID) || hasPane && !fallbackPaneRe.MatchString(pane) {
		return "", "", false
	}
	return crewID, pane, true
}

// readTaskHeader reads worktree's WORKER_TASK.md. A symlink or anything but a
// regular file is refused, including one swapped in after the Lstat: the open
// follows no symlink and never blocks on a FIFO, and the opened file must be the
// one Lstat saw. cache is consulted and updated by path.
func readTaskHeader(worktree string, cache map[string]cachedHeader) (taskHeader, bool) {
	path := filepath.Join(worktree, taskHeaderFile)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		delete(cache, path)
		return taskHeader{}, false
	}
	if c, ok := cache[path]; ok && c.mtimeNano == fi.ModTime().UnixNano() && c.size == fi.Size() {
		return c.header, true
	}
	delete(cache, path)
	f, ok := openRegular(path, fi)
	if !ok {
		return taskHeader{}, false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, taskHeaderCap))
	if err != nil {
		return taskHeader{}, false
	}
	crew, pane, ok := parseTaskHeader(buf, len(buf) == taskHeaderCap)
	if !ok {
		return taskHeader{}, false
	}
	h := taskHeader{crewID: crew, dispatcherPane: pane, mtime: fi.ModTime().Unix()}
	cache[path] = cachedHeader{mtimeNano: fi.ModTime().UnixNano(), size: fi.Size(), header: h}
	return h, true
}

// openRegular opens path and returns it only when it is the same regular file
// want describes; otherwise it closes the file and reports false.
func openRegular(path string, want os.FileInfo) (*os.File, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // a file named taskHeaderFile in a worktree of a listed window; O_NOFOLLOW|O_NONBLOCK refuse a symlink or FIFO swapped in after the Lstat
	if err != nil {
		return nil, false
	}
	if of, err := f.Stat(); err != nil || !of.Mode().IsRegular() || !os.SameFile(want, of) {
		_ = f.Close()
		return nil, false
	}
	return f, true
}

// header reads worktree's task header through taskHeaders, or the cached real
// reader when none is set.
func (s *CrewSource) header(worktree string) (taskHeader, bool) {
	if s.taskHeaders != nil {
		return s.taskHeaders(worktree)
	}
	if s.headerCache == nil {
		s.headerCache = map[string]cachedHeader{}
	}
	return readTaskHeader(worktree, s.headerCache)
}

// fallbackInput is what scan has already worked out when it asks for the
// fallback's runs.
type fallbackInput struct {
	buses      []string
	idsByBus   map[string]map[string]crewIdentity
	joinedOn   map[string]string // crew id -> bus its dispatcher is registered on
	registered map[string]bool   // panes some crew's dispatcher is registered on
	listed     map[rowKey]bool   // workers some bus's crew view lists
	taken      map[string]Run    // scan's runs so far
	homes      map[string]string
	liveByCrew map[string]int
	wins       []tmux.WindowOptions
	panes      []tmux.PaneOptions
	hookPanes  map[string]hub.SessionView
	promptFree promptFreeFunc
}

// inferredRuns returns the runs the fallback adds, by registry key: a
// dispatcher layer for each pane its crew's workers agree on, and an
// identity-only layer for each corroborated worker no crew view lists (a listed
// worker keeps the view's card even when its pane join was refused, but still
// votes for its dispatcher).
// Registration always wins: a crew with any registered join, and any pane that
// is registered or already keyed, is left alone.
func (s *CrewSource) inferredRuns(in fallbackInput) map[string]Run {
	out := map[string]Run{}
	headers := map[string][]taskHeader{} // crew id -> corroborated workers' headers
	for _, bus := range in.buses {
		ids := in.idsByBus[bus]
		for _, branch := range slices.Sorted(maps.Keys(ids)) {
			id := ids[branch]
			if id.crew == "" || in.joinedOn[id.crew] != "" {
				continue
			}
			joinBus := workerBus(bus, id.crew, id)
			tree := worktreeFor(joinBus, branch, in.wins, s.crewDir)
			if tree == "" {
				continue
			}
			h, ok := s.header(tree)
			if !ok || h.crewID != id.crew {
				continue
			}
			headers[id.crew] = append(headers[id.crew], h)
			if in.listed[rowKey{id.crew, branch}] {
				continue
			}
			pane, n := resolvePaneWith(joinBus, branch, FromCrewState(id.state), id.statusTS/1000, id.session, id.engineSession, in.hookPanes, in.wins, in.panes, s.crewDir, s.procStart, false, in.promptFree)
			if n != 1 || in.registered[pane] {
				continue
			}
			if _, taken := in.taken[pane]; taken {
				continue
			}
			if _, claimed := out[pane]; claimed {
				continue
			}
			out[pane] = Run{Role: RoleWorker, Branch: branch, Project: ProjectFromCommonDir(filepath.Dir(joinBus)), Crew: &CrewRef{
				Name: id.crew, Codename: id.codename, Color: id.color, Title: id.title, Tier: id.tier, Model: id.model,
				Sessions: id.sessions, Home: in.homes[id.crew], Inferred: true,
			}}
		}
	}

	byID := make(map[string]tmux.PaneOptions, len(in.panes))
	for _, p := range in.panes {
		byID[p.PaneID] = p
	}
	byTarget := windowsByTarget(in.wins)
	for pane, crew := range inferDispatchers(headers, func(id string, mtime int64) bool {
		p, listed := byID[id]
		_, hasHook := in.hookPanes[id]
		return listed && (p.ClaudeStatus != "" || p.AgentScreen != "" || hasHook) && !p.IsRolePane() &&
			byTarget[p.Target].CrewName == dispatcherCrewName && p.ServerStart > 0 && p.ServerStart <= mtime
	}) {
		if _, taken := in.taken[pane]; taken || in.registered[pane] {
			continue
		}
		out[pane] = Run{Role: RoleDispatcher, Crew: &CrewRef{Name: crew, Home: in.homes[crew], LiveWorkers: in.liveByCrew[crew], Inferred: true}}
	}
	return out
}

// inferDispatchers maps pane id -> crew id from each crew's corroborated worker
// headers. First every raw vote of every crew is recorded, and a pane two crews
// voted for goes to neither, even when one of them is discarded below. Then a
// crew's votes must all name one pane, checked before that pane is vetted, so a
// stale pre-handoff header is never outvoted into a different pane. usable
// reports whether a pane may be a dispatcher given the oldest header mtime
// among its voters (a tmux restart reuses pane ids, so the pane's server must
// predate every vote).
func inferDispatchers(headers map[string][]taskHeader, usable func(pane string, mtime int64) bool) map[string]string {
	voters := map[string]map[string]bool{} // pane -> crews that voted for it
	for crew, hs := range headers {
		for _, h := range hs {
			if h.dispatcherPane == "" {
				continue
			}
			if voters[h.dispatcherPane] == nil {
				voters[h.dispatcherPane] = map[string]bool{}
			}
			voters[h.dispatcherPane][crew] = true
		}
	}
	out := map[string]string{}
	for _, crew := range slices.Sorted(maps.Keys(headers)) {
		pane, mtime := "", int64(0)
		agreed := true
		for _, h := range headers[crew] {
			if h.dispatcherPane == "" {
				continue
			}
			if pane != "" && pane != h.dispatcherPane {
				agreed = false
				break
			}
			if pane == "" || h.mtime < mtime {
				mtime = h.mtime
			}
			pane = h.dispatcherPane
		}
		if !agreed || pane == "" || len(voters[pane]) > 1 || mtime <= 0 || !usable(pane, mtime) {
			continue
		}
		out[pane] = crew
	}
	return out
}
