package runs

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/tmux"
)

// lister is what TmuxSource needs from a tmux client — narrow enough that a
// fake can drive TmuxSource.Run in tests without shelling out. *tmux.Client
// satisfies it already, so no production call site changes.
type lister interface {
	ListWindowOptions() ([]tmux.WindowOptions, error)
	ListPaneOptions() ([]tmux.PaneOptions, error)
}

// TmuxSource reads the enrichment lazytmux already computes and parks in tmux
// user-options: branch, worktree, linked issue, PR state and crew membership.
// Houston never recomputes any of it. In tmux mode the crew membership is
// dropped: the windows' @crew_name/@crew_color and the panes'
// @crew_role=super are ignored.
type TmuxSource struct {
	client   lister
	every    time.Duration
	projects *projectResolver
	crew     bool
}

func NewTmuxSource(c lister, every time.Duration, m mode.Mode) *TmuxSource {
	if every <= 0 {
		every = 2 * time.Second
	}
	return &TmuxSource{client: c, every: every, projects: newProjectResolver(), crew: m != mode.Tmux}
}

func (s *TmuxSource) Name() string { return "tmux" }

func (s *TmuxSource) Run(ctx context.Context, out chan<- Delta) error {
	t := time.NewTicker(s.every)
	defer t.Stop()

	seen := map[string]bool{}
	for {
		wins, winErr := s.client.ListWindowOptions()
		if winErr != nil {
			slog.Debug("tmux window options", "error", winErr)
		}
		panes, paneErr := s.client.ListPaneOptions()
		if paneErr != nil {
			slog.Debug("tmux pane options", "error", paneErr)
		}

		// A transient tmux error is not evidence that every pane vanished:
		// skip the tick entirely rather than emitting Gone for everything seen.
		if winErr == nil && paneErr == nil {
			if !s.crew {
				wins = tmux.WithoutCrew(wins)
				panes = tmux.WithoutSuper(panes)
			}
			now := map[string]bool{}
			for _, d := range deltasFromTmux(wins, panes, s.projects.project) {
				now[d.Key] = true
				select {
				case out <- d:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			for key := range seen {
				if !now[key] {
					select {
					case out <- Delta{Source: s.Name(), Key: key, Gone: true}:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			seen = now
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// deltasFromTmux joins each pane to its window's enrichment. A pane whose
// window was not listed is skipped rather than emitted bare — it means the two
// queries raced a window closing. project maps a git root to its main repo's
// name.
func deltasFromTmux(wins []tmux.WindowOptions, panes []tmux.PaneOptions, project func(root string) string) []Delta {
	byTarget := windowsByTarget(wins)

	out := make([]Delta, 0, len(panes))
	for _, p := range panes {
		// A role-grid pane parks on the crew bus under role:<branch>:<role>,
		// not worker:<branch> — it must never surface as its own run.
		if p.IsRolePane() {
			continue
		}
		w, ok := byTarget[p.Target]
		if !ok {
			continue
		}
		// A super pane must not inherit its window's branch, repo, issue or PR:
		// in a worker's window they describe someone else, in a dispatcher's
		// they follow the agent's cwd into whatever repo it works in. It keeps
		// only a dispatcher window's crew identity.
		if p.IsSuper() {
			keep := tmux.WindowOptions{Session: w.Session, Window: w.Window}
			if w.CrewName == dispatcherCrewName {
				keep.CrewName, keep.CrewColor = w.CrewName, w.CrewColor
			}
			w = keep
		}

		r := Run{
			State:     FromClaudeStatus(p.ClaudeStatus),
			UpdatedAt: ClaudeStatusEpoch(p.ClaudeStatus),
			Branch:    w.Branch,
			Worktree:  w.GitRoot,
			Tmux:      &TmuxRef{Session: w.Session, Window: w.Window, PaneID: p.PaneID, Server: p.ServerPID},
			Activity:  Activity{Task: previewTask(p.ClaudeTask, w.Task)},
		}
		// A pane is an agent run only once lazytmux reports a claude_status for
		// it — an empty status means a shell, build or htop, and the enrichment
		// above (branch, issue, PR, crew) still reaches it harmlessly, but it
		// must not turn into a listed run in /api/runs.
		if p.ClaudeStatus != "" {
			r.Agent = "claude"
		}
		if w.GitRoot != "" {
			r.Repo = filepath.Base(w.GitRoot)
			r.Project = project(w.GitRoot)
		}
		if w.IssueID != "" && w.IssueID != noneSentinel {
			r.Issue = &IssueRef{ID: w.IssueID}
		}
		if w.PRNumber != "" && w.PRNumber != noneSentinel {
			r.PR = &PRRef{
				Number: w.PRNumber, State: unsentinel(w.PRState),
				CheckState: unsentinel(w.PRCheckState), Mergeable: unsentinel(w.PRMergeable),
			}
		}
		if isDispatcherPane(p, w) {
			r.Crew = &CrewRef{Codename: dispatcherCrewName, Color: tmuxColorToHex(w.CrewColor)}
			r.Role = RoleDispatcher
			r.SuperPane = p.IsSuper()
		} else if w.CrewName != "" {
			r.Crew = &CrewRef{Codename: w.CrewName, Color: tmuxColorToHex(w.CrewColor)}
			r.Role = RoleWorker
		}
		out = append(out, Delta{Source: "tmux", Key: p.PaneID, Run: r})
	}
	return out
}

// windowsByTarget indexes windows by the "session:window" string a pane
// carries as its Target. Both sources join panes to windows through it.
func windowsByTarget(wins []tmux.WindowOptions) map[string]tmux.WindowOptions {
	byTarget := make(map[string]tmux.WindowOptions, len(wins))
	for _, w := range wins {
		byTarget[fmt.Sprintf("%s:%d", w.Session, w.Window)] = w
	}
	return byTarget
}

// dispatcherCrewName is the @crew_name the dispatcher launcher sets on a
// dispatcher window; workers carry their codename instead.
const dispatcherCrewName = "dispatcher"

// noneSentinel is what lazytmux writes to a window option that has no value.
const noneSentinel = "none"

func unsentinel(v string) string {
	if v == noneSentinel {
		return ""
	}
	return v
}

// isDispatcherPane reports whether p hosts a dispatcher. A plain dispatcher is
// known only by its window's @crew_name; the super pane also carries a pane
// option that moves with it, so it stays a dispatcher in any window.
func isDispatcherPane(p tmux.PaneOptions, w tmux.WindowOptions) bool {
	return w.CrewName == dispatcherCrewName || p.IsSuper()
}
