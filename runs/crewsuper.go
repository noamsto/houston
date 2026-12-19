package runs

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

// superBusPrefix starts the synthetic bus key of a super crew. It is not a
// path, so it never collides with a real <common>/crew dir, and it carries the
// crew id, so a super relaunched under a new crew gets a new key.
const superBusPrefix = "crew-super:"

// superBus is the bus key a super crew is read under.
func superBus(crew string) string { return superBusPrefix + crew }

func isSuperBus(bus string) bool { return strings.HasPrefix(bus, superBusPrefix) }

// busProject is the project a bus names: none for a super bus, which belongs
// to no repo, else the repo of its common dir.
func busProject(bus string) string {
	if isSuperBus(bus) {
		return ""
	}
	return ProjectFromCommonDir(filepath.Dir(bus))
}

const (
	// superRecheck is how often `crew crews` may run for a super pane with no
	// known crew.
	superRecheck = 30 * time.Second
	// superListTimeout bounds one `crew crews`, so a hung crew cannot stall the tick.
	superListTimeout = 5 * time.Second
)

// superCrew is what discovery knows of one super pane: the crew it found under
// the pane's process (empty when none) and when it last listed.
type superCrew struct {
	panePID, pid int
	crew, root   string
	checked      time.Time
	// err is the last discovery problem, kept so a condition that holds every
	// recheck is logged once.
	err string
}

// discoverSupers maps each listed super pane (@crew_role super, in any window,
// with an engine status or a live hook session)
// to its crew: the live crew `crew crews`, run in the pane's folder (see superDir), lists with a
// pid under the pane's process, greatest id winning. A known crew is kept only
// while its pid is alive and still under the same pane process; a failed check
// drops it at once, and a pane with no crew relists at most every
// superRecheck. Panes it finds no crew for are left out.
func (s *CrewSource) discoverSupers(panes []tmux.PaneOptions, hookPanes map[string]hub.SessionView, now time.Time) map[string]superCrew {
	if s.crewRun == nil {
		return nil
	}
	if s.supers == nil {
		s.supers = map[string]superCrew{}
	}
	listed := map[string]bool{}
	out := map[string]superCrew{}
	for _, p := range panes {
		_, hasHook := hookPanes[p.PaneID]
		if !p.IsSuper() || p.ClaudeStatus == "" && p.AgentScreen == "" && !hasHook {
			continue
		}
		listed[p.PaneID] = true
		prev := s.supers[p.PaneID]
		sc := prev
		if sc.crew != "" && (sc.panePID != p.PanePID || !s.ownsPane(sc.pid, p.PanePID)) {
			sc = superCrew{checked: sc.checked}
		}
		if sc.crew == "" && (sc.checked.IsZero() || now.Sub(sc.checked) >= superRecheck) {
			if dir := superDir(p); dir != "" {
				sc = s.listSuper(p, dir, now)
			} else {
				sc.err = "super pane start path, cwd and home dir are all missing: " + p.StartPath
			}
		}
		if sc.err != "" && sc.err != prev.err {
			slog.Warn("crew source: super crew discovery", "pane", p.PaneID, "problem", sc.err)
		}
		s.supers[p.PaneID] = sc
		if sc.crew != "" {
			out[p.PaneID] = sc
		}
	}
	for id := range s.supers {
		if !listed[id] {
			delete(s.supers, id)
		}
	}
	return out
}

// listSuper runs `crew crews` in dir for the crew p's process runs. A
// failed listing (recorded in err) or no match is an entry with no crew, so the
// backoff holds.
func (s *CrewSource) listSuper(p tmux.PaneOptions, dir string, now time.Time) superCrew {
	sc := superCrew{panePID: p.PanePID, checked: now}
	ctx, cancel := context.WithTimeout(context.Background(), superListTimeout)
	defer cancel()
	rows, err := crewview.ListCrews(ctx, s.crewRun, dir, false)
	if err != nil {
		sc.err = err.Error()
		return sc
	}
	for _, r := range rows {
		if !r.Alive || r.PID <= 0 || !fallbackCrewRe.MatchString(r.ID) || r.ID <= sc.crew || !s.ownsPane(r.PID, p.PanePID) {
			continue
		}
		sc.crew, sc.pid, sc.root = r.ID, r.PID, dir
	}
	return sc
}

// superDir is the folder a super pane's discovery runs in: its start path, else
// its cwd, else the home dir. The start path can be gone while the pane lives on
// (its worktree was reaped), so the later folders stand in. Empty when none is a
// directory.
func superDir(p tmux.PaneOptions) string {
	if isDir(p.StartPath) {
		return p.StartPath
	}
	if isDir(p.Cwd) {
		return p.Cwd
	}
	if home, err := os.UserHomeDir(); err == nil && isDir(home) {
		return home
	}
	return ""
}

// ownsPane is the dispatcher join's process check for a pid crew listed.
func (s *CrewSource) ownsPane(pid, panePID int) bool {
	return dispatcherOwnsPane(&crewview.Dispatcher{PID: &pid}, panePID, s.procs)
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.IsDir()
}
