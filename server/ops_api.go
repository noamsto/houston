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

// opsSections are the independently fetched parts of opsResponse; each costs
// crew a different time, so each has its own endpoint and cache.
var opsSections = []string{"usage", "capacity", "settings", "crews", "policies"}

// opsCache holds each section's last read. A section past its TTL answers with
// the stale read at once and refreshes in the background; only a section never
// read yet makes its request wait. At most one crew fetch per section runs at
// a time, whoever asks.
type opsCache struct {
	mu       sync.Mutex
	sections map[string]*opsEntry
}

type opsEntry struct {
	at      time.Time
	data    *opsResponse
	loading chan struct{} // non-nil while a fetch runs; closed when it ends
}

// get returns the section's read, starting a background fetch when it is
// missing or stale. A request that must wait gives up when ctx ends; the fetch
// keeps going so the next request finds the read.
func (c *opsCache) get(ctx context.Context, section string, fetch func(context.Context) *opsResponse) (*opsResponse, error) {
	c.mu.Lock()
	if c.sections == nil {
		c.sections = map[string]*opsEntry{}
	}
	e := c.sections[section]
	if e == nil {
		e = &opsEntry{}
		c.sections[section] = e
	}
	if (e.data == nil || time.Since(e.at) >= opsTTL) && e.loading == nil {
		done := make(chan struct{})
		e.loading = done
		go func() {
			var data *opsResponse
			defer func() {
				if r := recover(); r != nil {
					slog.Error("ops: crew read panicked", "panic", r)
				}
				c.mu.Lock()
				if data != nil {
					e.data, e.at = data, time.Now()
				} else {
					e.at = time.Now() // retry after a TTL, not in a loop
				}
				e.loading = nil
				c.mu.Unlock()
				close(done)
			}()
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opsTimeout)
			defer cancel()
			data = fetch(fctx)
		}()
	}
	if e.data != nil {
		data := e.data
		c.mu.Unlock()
		return data, nil
	}
	done := e.loading
	c.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.data, nil
}

// handleOps serves one section of the fleet's quota, capacity, run settings,
// queue and policies. Every command it runs is a read: the budget view reports
// the cache without probing, and the list subcommands only fold the bus.
//
//	GET /api/ops/{section} → opsResponse holding only that section's fields
func (s *Server) handleOps(w http.ResponseWriter, r *http.Request) {
	if s.crewCLI == nil {
		http.Error(w, "crew is not available", http.StatusServiceUnavailable)
		return
	}
	section := r.PathValue("section")
	if !slices.Contains(opsSections, section) {
		http.NotFound(w, r)
		return
	}
	data, err := s.ops.get(r.Context(), section, func(ctx context.Context) *opsResponse { return s.fetchOps(ctx, section) })
	if err != nil {
		return
	}
	if data == nil {
		http.Error(w, "crew read failed", http.StatusBadGateway)
		return
	}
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

// fetchOps reads one section's crew commands.
func (s *Server) fetchOps(ctx context.Context, section string) *opsResponse {
	resp := &opsResponse{GeneratedAt: time.Now().Unix(), Hosts: []crewview.Host{}, Crews: []opsCrew{}, Policies: []opsPolicies{}}
	switch section {
	case "usage":
		u, err := crewview.FetchUsage(ctx, s.crewCLI, "")
		if err != nil {
			resp.UsageError = opsError("budget", err)
		} else {
			resp.Usage = &u
		}
	case "capacity":
		c, hosts, err := crewview.FetchCapacity(ctx, s.crewCLI, "")
		if hosts != nil {
			resp.Hosts = hosts
		}
		if err != nil {
			resp.CapacityError = opsError("fleet", err)
		} else {
			resp.Capacity = c
		}
	case "settings":
		st, err := crewview.FetchRunSettings(ctx, s.crewCLI, "")
		if err != nil {
			resp.SettingsError = opsError("settings", err)
		} else {
			resp.Settings = &st
		}
	case "crews":
		resp.Crews = s.fetchCrews(ctx, s.opsDispatchers())
	case "policies":
		resp.Policies = s.fetchPolicies(ctx, s.opsDispatchers())
	}
	return resp
}

func (s *Server) opsDispatchers() []opsDispatcher {
	if s.runs == nil {
		return nil
	}
	return opsDispatchers(s.runs.Snapshot())
}

func (s *Server) fetchCrews(ctx context.Context, dispatchers []opsDispatcher) []opsCrew {
	crews := make([]opsCrew, len(dispatchers))
	var wg sync.WaitGroup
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
			crews[i] = c
		})
	}
	wg.Wait()
	return crews
}

// fetchPolicies reads policies per repo: one read per distinct repository,
// keyed by its git common dir (a project name is only the basename, which two
// repos can share), else by the worktree itself.
func (s *Server) fetchPolicies(ctx context.Context, dispatchers []opsDispatcher) []opsPolicies {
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
	return policies
}

// opsError logs crew's failure and answers a fixed message: crew's stderr can
// name paths, and the client needs only to know the section is unavailable.
func opsError(section string, err error) string {
	slog.Warn("ops: crew read failed", "section", section, "error", err)
	return section + " unavailable"
}
