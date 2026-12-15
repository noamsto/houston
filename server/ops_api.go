package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/runs"
)

// opsTTL is how long one read of crew's views serves the Crew and Usage tabs:
// each view costs crew a couple of seconds, and quota moves in minutes.
const (
	opsTTL     = 30 * time.Second
	opsTimeout = 20 * time.Second
)

// opsResponse is the Crew and Usage tabs' data. Every section carries its own
// error, so one crew command failing never blanks the rest.
type opsResponse struct {
	GeneratedAt   int64                 `json:"generated_at"`
	Usage         *crewview.Usage       `json:"usage,omitempty"`
	UsageError    string                `json:"usage_error,omitempty"`
	Capacity      *crewview.Capacity    `json:"capacity,omitempty"`
	Hosts         []crewview.Host       `json:"hosts"`
	CapacityError string                `json:"capacity_error,omitempty"`
	Settings      *crewview.RunSettings `json:"settings,omitempty"`
	SettingsError string                `json:"settings_error,omitempty"`
	Crews         []opsCrew             `json:"crews"`
	Policies      []opsPolicies         `json:"policies"`
}

type opsCrew struct {
	Crew       string                `json:"crew"`
	Queue      []crewview.QueuedTask `json:"queue"`
	QueueError string                `json:"queue_error,omitempty"`
	Holds      []crewview.Hold       `json:"holds"`
	HoldsError string                `json:"holds_error,omitempty"`
}

type opsPolicies struct {
	Project  string            `json:"project"`
	Policies []crewview.Policy `json:"policies"`
	Error    string            `json:"error,omitempty"`
}

// opsCache holds the last read; mu also serialises reads, so concurrent
// requests past the TTL wait for one fetch instead of each starting crew.
type opsCache struct {
	mu   sync.Mutex
	at   time.Time
	data *opsResponse
}

// handleOps serves the fleet's quota, capacity, run settings, queue and
// policies. Every command it runs is a read: the budget view reports the cache
// without probing, and the list subcommands only fold the bus.
//
//	GET /api/ops → opsResponse
func (s *Server) handleOps(w http.ResponseWriter, r *http.Request) {
	if s.crewCLI == nil {
		http.Error(w, "crew is not available", http.StatusServiceUnavailable)
		return
	}
	s.ops.mu.Lock()
	if s.ops.data == nil || time.Since(s.ops.at) >= opsTTL {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), opsTimeout)
		s.ops.data = s.fetchOps(ctx)
		cancel()
		s.ops.at = time.Now()
	}
	data := s.ops.data
	s.ops.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(data)
}

// opsDispatcher is one local dispatcher the Crew tab reads a queue for.
type opsDispatcher struct {
	crew, worktree, project string
}

// opsDispatchers lists the local dispatchers crew's registry names, one per
// crew. An inferred crew name is display-only, so it is never passed to crew.
func opsDispatchers(snap []runs.Run) []opsDispatcher {
	var out []opsDispatcher
	seen := map[string]bool{}
	for _, r := range snap {
		if r.Host != "" || r.Role != runs.RoleDispatcher || r.Crew == nil || r.Crew.Name == "" || r.Crew.Inferred || r.Crew.History {
			continue
		}
		if seen[r.Crew.Name] {
			continue
		}
		seen[r.Crew.Name] = true
		out = append(out, opsDispatcher{crew: r.Crew.Name, worktree: r.Worktree, project: r.Project})
	}
	slices.SortFunc(out, func(a, b opsDispatcher) int { return strings.Compare(a.crew, b.crew) })
	return out
}

func (s *Server) fetchOps(ctx context.Context) *opsResponse {
	var dispatchers []opsDispatcher
	if s.runs != nil {
		dispatchers = opsDispatchers(s.runs.Snapshot())
	}
	resp := &opsResponse{
		GeneratedAt: time.Now().Unix(),
		Hosts:       []crewview.Host{},
		Crews:       make([]opsCrew, len(dispatchers)),
		Policies:    []opsPolicies{},
	}
	// Policies are per repo: one read per distinct repository, keyed by its
	// git common dir (a project name is only the basename, which two repos can
	// share), else by the worktree itself.
	var policyDirs []opsDispatcher
	repos := map[string]bool{}
	for _, d := range dispatchers {
		if d.worktree == "" {
			continue
		}
		key, err := gitCommonDir(d.worktree)
		if err != nil {
			key = d.worktree
		}
		if repos[key] {
			continue
		}
		repos[key] = true
		policyDirs = append(policyDirs, d)
	}
	policies := make([]opsPolicies, len(policyDirs))

	var wg sync.WaitGroup
	wg.Go(func() {
		u, err := crewview.FetchUsage(ctx, s.crewCLI, "")
		if err != nil {
			resp.UsageError = opsError("budget", err)
			return
		}
		resp.Usage = &u
	})
	wg.Go(func() {
		c, hosts, err := crewview.FetchCapacity(ctx, s.crewCLI, "")
		if hosts != nil {
			resp.Hosts = hosts
		}
		if err != nil {
			resp.CapacityError = opsError("fleet", err)
			return
		}
		resp.Capacity = c
	})
	wg.Go(func() {
		st, err := crewview.FetchRunSettings(ctx, s.crewCLI, "")
		if err != nil {
			resp.SettingsError = opsError("settings", err)
			return
		}
		resp.Settings = &st
	})
	for i, d := range dispatchers {
		wg.Go(func() {
			c := opsCrew{Crew: d.crew, Queue: []crewview.QueuedTask{}, Holds: []crewview.Hold{}}
			if q, err := crewview.FetchQueue(ctx, s.crewCLI, "", d.crew); err != nil {
				c.QueueError = opsError("queue", err)
			} else {
				c.Queue = q
			}
			if h, err := crewview.FetchHolds(ctx, s.crewCLI, "", d.crew); err != nil {
				c.HoldsError = opsError("holds", err)
			} else {
				c.Holds = h
			}
			resp.Crews[i] = c
		})
	}
	for i, d := range policyDirs {
		wg.Go(func() {
			p := opsPolicies{Project: d.project, Policies: []crewview.Policy{}}
			got, err := crewview.FetchPolicies(ctx, s.crewCLI, d.worktree)
			if err != nil {
				p.Error = opsError("policy", err)
			} else {
				p.Policies = got
			}
			policies[i] = p
		})
	}
	wg.Wait()
	resp.Policies = policies
	return resp
}

// opsError logs crew's failure and answers a fixed message: crew's stderr can
// name paths, and the client needs only to know the section is unavailable.
func opsError(section string, err error) string {
	slog.Warn("ops: crew read failed", "section", section, "error", err)
	return section + " unavailable"
}
