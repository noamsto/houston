package crewview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The ops views are read-only: crew dash's budget view reads the cache through
// `refresh-budget --report`, which never probes or writes it, and the list
// subcommands only fold the bus. Each decoder copies an allowlist of fields, so
// a field crew adds later (a key file path, a pane, a spec) never reaches the
// wire by default. Every figure is crew's own, passed through as crew states
// it: houston derives no state, target, pace or projection of its own.

// Usage is the budget view: every engine crew knows of, enabled or not.
type Usage struct {
	FetchedAt int64    `json:"fetched_at,omitempty"` // unix seconds the cache was probed
	Engines   []Engine `json:"engines"`
	Warnings  []string `json:"warnings,omitempty"`
}

type Engine struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Known is false when the cache has no figures for the engine: its probe
	// failed or it was never probed. Unknown is never "exhausted".
	Known         bool     `json:"known"`
	Plan          string   `json:"plan,omitempty"`
	Unlimited     bool     `json:"unlimited,omitempty"`
	LimitReached  string   `json:"limit_reached,omitempty"` // crew's reason; "" when not reached
	LimitResetsAt int64    `json:"limit_resets_at,omitempty"`
	Windows       []Window `json:"windows"`
	Spend         *Spend   `json:"spend,omitempty"`
}

type Window struct {
	Key      string  `json:"key"`
	Pool     string  `json:"pool,omitempty"`
	UsedPct  float64 `json:"used_pct"`
	ResetsAt *int64  `json:"resets_at,omitempty"`
	// AheadPts is used minus elapsed, in percentage points: above zero the
	// window burns faster than it elapses. Nil when crew has no elapsed figure.
	AheadPts *int64 `json:"ahead_pts,omitempty"`
	Verdict  string `json:"verdict,omitempty"`
}

// Spend is a dollar-billed engine's month (pi on openrouter).
type Spend struct {
	SpendUSD  *float64 `json:"spend_usd,omitempty"`
	TargetUSD *float64 `json:"target_usd,omitempty"`
	// TargetSource is where crew took the target from: "config" (the
	// operator's own) or "key_limit".
	TargetSource      string   `json:"target_source,omitempty"`
	KeyLimitUSD       *float64 `json:"key_limit_usd,omitempty"`
	KeyLimitLeftUSD   *float64 `json:"key_limit_left_usd,omitempty"`
	ElapsedPct        *float64 `json:"elapsed_pct,omitempty"`
	ProjectedUSD      *float64 `json:"projected_usd,omitempty"`
	ProjectionMessage string   `json:"projection,omitempty"`
}

type budgetDoc struct {
	SchemaVersion int `json:"schema_version"`
	Report        *struct {
		FetchedEpoch *int64                      `json:"fetched_epoch"`
		Engines      map[string]*budgetEngineDoc `json:"engines"`
	} `json:"report"`
	Enabled  map[string]bool `json:"enabled"`
	Warnings []string        `json:"warnings"`
	Error    *string         `json:"error"`
}

type budgetEngineDoc struct {
	PlanType             *string  `json:"plan_type"`
	Unlimited            bool     `json:"unlimited"`
	SpendUSD             *float64 `json:"spend_usd"`
	TargetUSD            *float64 `json:"target_usd"`
	TargetSource         *string  `json:"target_source"`
	KeyLimitUSD          *float64 `json:"key_limit_usd"`
	KeyLimitRemainingUSD *float64 `json:"key_limit_remaining_usd"`
	ElapsedPct           *float64 `json:"elapsed_pct"`
	ProjectedMonthEndUSD *float64 `json:"projected_month_end_usd"`
	Projection           *string  `json:"projection"`
	Windows              []struct {
		Key      string  `json:"key"`
		Pool     *string `json:"pool"`
		UsedPct  float64 `json:"used_pct"`
		ResetsAt *int64  `json:"resets_at"`
		AheadPts *int64  `json:"ahead_pts"`
		Verdict  *string `json:"verdict"`
	} `json:"windows"`
	LimitReached json.RawMessage `json:"limit_reached"`
}

// FetchUsage reads crew dash's budget view.
func FetchUsage(ctx context.Context, run Runner, dir string) (Usage, error) {
	out, err := run(ctx, dir, "dash", "--json", "--view", "budget")
	if err != nil {
		return Usage{}, err
	}
	return DecodeUsage(out)
}

func DecodeUsage(b []byte) (Usage, error) {
	var doc budgetDoc
	if err := json.Unmarshal(bytes.TrimSpace(b), &doc); err != nil {
		return Usage{}, fmt.Errorf("budget view: %w", err)
	}
	if err := checkSchema(doc.SchemaVersion); err != nil {
		return Usage{}, err
	}
	if doc.Error != nil && *doc.Error != "" {
		return Usage{}, fmt.Errorf("budget view: %s", headLine(*doc.Error))
	}
	u := Usage{Engines: []Engine{}, Warnings: doc.Warnings}
	names := map[string]bool{}
	for n := range doc.Enabled {
		names[n] = true
	}
	var engines map[string]*budgetEngineDoc
	if doc.Report != nil {
		engines = doc.Report.Engines
		if doc.Report.FetchedEpoch != nil {
			u.FetchedAt = *doc.Report.FetchedEpoch
		}
	}
	for n := range engines {
		names[n] = true
	}
	for _, n := range sortedKeys(names) {
		// crew's null enabled map means every engine is enabled.
		e := Engine{Name: n, Enabled: doc.Enabled == nil || doc.Enabled[n], Windows: []Window{}}
		if d := engines[n]; d != nil {
			fillEngine(&e, d)
		}
		u.Engines = append(u.Engines, e)
	}
	return u, nil
}

func fillEngine(e *Engine, d *budgetEngineDoc) {
	e.Known = true
	e.Plan = deref(d.PlanType)
	e.Unlimited = d.Unlimited
	var lr struct {
		Reason   string `json:"reason"`
		ResetsAt int64  `json:"resets_at"`
	}
	if len(d.LimitReached) > 0 && json.Unmarshal(d.LimitReached, &lr) == nil {
		e.LimitReached = lr.Reason
		e.LimitResetsAt = lr.ResetsAt
	}
	for _, w := range d.Windows {
		e.Windows = append(e.Windows, Window{
			Key:      w.Key,
			Pool:     deref(w.Pool),
			UsedPct:  w.UsedPct,
			ResetsAt: w.ResetsAt,
			AheadPts: w.AheadPts,
			Verdict:  strings.TrimSpace(deref(w.Verdict)),
		})
	}
	if d.SpendUSD == nil && d.KeyLimitUSD == nil {
		return
	}
	e.Spend = &Spend{
		SpendUSD:          d.SpendUSD,
		TargetUSD:         d.TargetUSD,
		TargetSource:      deref(d.TargetSource),
		KeyLimitUSD:       d.KeyLimitUSD,
		KeyLimitLeftUSD:   d.KeyLimitRemainingUSD,
		ElapsedPct:        d.ElapsedPct,
		ProjectedUSD:      d.ProjectedMonthEndUSD,
		ProjectionMessage: deref(d.Projection),
	}
}

// Capacity is the fleet view's machine capacity: worker slots by tier weight,
// load, local model slots and which engines take work now.
type Capacity struct {
	SlotBudget  int          `json:"slot_budget"`
	SlotWeight  int          `json:"slot_weight"`
	SlotFree    int          `json:"slot_free"`
	Load1       *float64     `json:"load1,omitempty"`
	Cores       *int         `json:"cores,omitempty"`
	LoadOver    bool         `json:"load_over"`
	LocalModels []LocalModel `json:"local_models"`
	Gates       []EngineGate `json:"gates"`
}

type LocalModel struct {
	ID            string `json:"id"`
	MaxConcurrent int    `json:"max_concurrent"`
	InUse         int    `json:"in_use"`
}

type EngineGate struct {
	Engine       string   `json:"engine"`
	InBudget     bool     `json:"in_budget"`
	LimitReached bool     `json:"limit_reached"`
	HotWindows   []string `json:"hot_windows"`
}

type Host struct {
	Name string `json:"name"`
	// Online is crew's reach probe: null when no probe has run.
	Online *bool  `json:"online"`
	Peer   bool   `json:"peer,omitempty"`
	Error  string `json:"error,omitempty"`
}

type fleetDoc struct {
	SchemaVersion int `json:"schema_version"`
	// Capacity's figures are null when crew's fleet status read failed; the
	// reason is then in Errors.
	Capacity *struct {
		Budget      *int         `json:"budget"`
		Weight      *int         `json:"weight"`
		Free        *int         `json:"free"`
		Load1       *float64     `json:"load1"`
		Cores       *int         `json:"cores"`
		LoadOver    *bool        `json:"load_over"`
		LocalModels []LocalModel `json:"local_models"`
		Engines     []EngineGate `json:"engines"`
	} `json:"capacity"`
	Hosts []struct {
		Name  string `json:"name"`
		Peer  bool   `json:"peer"`
		Reach struct {
			Online *bool   `json:"online"`
			Error  *string `json:"error"`
		} `json:"reach"`
	} `json:"hosts"`
	Errors []string `json:"errors"`
}

// FetchCapacity reads crew dash's fleet view for capacity and hosts.
func FetchCapacity(ctx context.Context, run Runner, dir string) (*Capacity, []Host, error) {
	out, err := run(ctx, dir, "dash", "--json", "--view", "fleet")
	if err != nil {
		return nil, nil, err
	}
	return DecodeCapacity(out)
}

func DecodeCapacity(b []byte) (*Capacity, []Host, error) {
	var doc fleetDoc
	if err := json.Unmarshal(bytes.TrimSpace(b), &doc); err != nil {
		return nil, nil, fmt.Errorf("fleet view: %w", err)
	}
	if err := checkSchema(doc.SchemaVersion); err != nil {
		return nil, nil, err
	}
	hosts := []Host{}
	for _, h := range doc.Hosts {
		hosts = append(hosts, Host{Name: h.Name, Online: h.Reach.Online, Peer: h.Peer, Error: headLine(deref(h.Reach.Error))})
	}
	c := doc.Capacity
	if c == nil || c.Budget == nil || c.Weight == nil || c.Free == nil {
		reason := "no capacity figures"
		if len(doc.Errors) > 0 {
			reason = headLine(doc.Errors[0])
		}
		return nil, hosts, fmt.Errorf("fleet view: %s", reason)
	}
	gates := c.Engines
	for i := range gates {
		if gates[i].HotWindows == nil {
			gates[i].HotWindows = []string{}
		}
	}
	return &Capacity{
		SlotBudget:  *c.Budget,
		SlotWeight:  *c.Weight,
		SlotFree:    *c.Free,
		Load1:       c.Load1,
		Cores:       c.Cores,
		LoadOver:    c.LoadOver != nil && *c.LoadOver,
		LocalModels: nonNilSlice(c.LocalModels),
		Gates:       nonNilSlice(gates),
	}, hosts, nil
}

// RunSettings is the settings that govern runs, from crew dash's settings
// view. Only these paths are read: the view also lists key file paths and
// every routing table.
type RunSettings struct {
	DispatcherAgent   string          `json:"dispatcher_agent,omitempty"`
	Model             string          `json:"model,omitempty"`
	Effort            string          `json:"effort,omitempty"`
	AutoCompact       int64           `json:"auto_compact,omitempty"`
	HandoffWarnTokens int64           `json:"handoff_warn_tokens,omitempty"`
	Engines           map[string]bool `json:"engines"`
}

type settingsDoc struct {
	SchemaVersion int `json:"schema_version"`
	Rows          []struct {
		Path  []string        `json:"path"`
		Value json.RawMessage `json:"value"`
	} `json:"rows"`
	Error *string `json:"error"`
}

func FetchRunSettings(ctx context.Context, run Runner, dir string) (RunSettings, error) {
	out, err := run(ctx, dir, "dash", "--json", "--view", "settings")
	if err != nil {
		return RunSettings{}, err
	}
	return DecodeRunSettings(out)
}

func DecodeRunSettings(b []byte) (RunSettings, error) {
	var doc settingsDoc
	if err := json.Unmarshal(bytes.TrimSpace(b), &doc); err != nil {
		return RunSettings{}, fmt.Errorf("settings view: %w", err)
	}
	if err := checkSchema(doc.SchemaVersion); err != nil {
		return RunSettings{}, err
	}
	if doc.Error != nil && *doc.Error != "" {
		return RunSettings{}, fmt.Errorf("settings view: %s", headLine(*doc.Error))
	}
	s := RunSettings{Engines: map[string]bool{}}
	defaults := map[string]map[string]json.RawMessage{}
	for _, r := range doc.Rows {
		switch {
		case slices.Equal(r.Path, []string{"dispatcherAgent"}):
			_ = json.Unmarshal(r.Value, &s.DispatcherAgent)
		case slices.Equal(r.Path, []string{"handoffWarnTokens"}):
			_ = json.Unmarshal(r.Value, &s.HandoffWarnTokens)
		case len(r.Path) == 2 && r.Path[0] == "enabledEngines":
			var on bool
			if json.Unmarshal(r.Value, &on) == nil {
				s.Engines[r.Path[1]] = on
			}
		case len(r.Path) == 3 && r.Path[0] == "orchestratorDefaults":
			d := defaults[r.Path[1]]
			if d == nil {
				d = map[string]json.RawMessage{}
				defaults[r.Path[1]] = d
			}
			d[r.Path[2]] = r.Value
		}
	}
	// The super agent's model and effort are its engine's orchestrator defaults.
	if d := defaults[s.DispatcherAgent]; d != nil {
		_ = json.Unmarshal(d["model"], &s.Model)
		_ = json.Unmarshal(d["effort"], &s.Effort)
		_ = json.Unmarshal(d["autoCompact"], &s.AutoCompact)
	}
	return s, nil
}

// QueuedTask is a filed task not yet dispatched.
type QueuedTask struct {
	ID    string   `json:"id"`
	Ref   string   `json:"ref,omitempty"`
	Title string   `json:"title,omitempty"`
	After []string `json:"after"`
}

// FetchQueue lists crew's queued tasks.
func FetchQueue(ctx context.Context, run Runner, dir, crew string) ([]QueuedTask, error) {
	if !crewIDRe.MatchString(crew) {
		return nil, fmt.Errorf("crew id %q is not a crew id", crew)
	}
	out, err := run(ctx, dir, "queue", "list", "--crew", crew, "--json")
	if err != nil {
		return nil, err
	}
	return DecodeQueue(out)
}

func DecodeQueue(b []byte) ([]QueuedTask, error) {
	var rows []struct {
		ID   string `json:"id"`
		Task struct {
			Ref   *string `json:"ref"`
			Title *string `json:"title"`
		} `json:"task"`
		After []string `json:"after"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &rows); err != nil {
		return nil, fmt.Errorf("queue list: %w", err)
	}
	out := []QueuedTask{}
	for _, r := range rows {
		out = append(out, QueuedTask{ID: r.ID, Ref: deref(r.Task.Ref), Title: deref(r.Task.Title), After: nonNilSlice(r.After)})
	}
	return out, nil
}

// Hold is a dispatch parked on a quota window, or on the fleet queue.
type Hold struct {
	ID       string `json:"id"`
	Ref      string `json:"ref,omitempty"`
	Title    string `json:"title,omitempty"`
	Tier     string `json:"tier,omitempty"`
	Engine   string `json:"engine,omitempty"` // the quota waited on; "" for a fleet hold
	Window   string `json:"window,omitempty"`
	ResetsAt int64  `json:"resets_at,omitempty"`
	Fleet    bool   `json:"fleet,omitempty"`
}

func FetchHolds(ctx context.Context, run Runner, dir, crew string) ([]Hold, error) {
	if !crewIDRe.MatchString(crew) {
		return nil, fmt.Errorf("crew id %q is not a crew id", crew)
	}
	out, err := run(ctx, dir, "hold", "list", "--crew", crew, "--json")
	if err != nil {
		return nil, err
	}
	return DecodeHolds(out)
}

func DecodeHolds(b []byte) ([]Hold, error) {
	var rows []struct {
		ID   string `json:"id"`
		Wait struct {
			Kind     string `json:"kind"`
			Engine   string `json:"engine"`
			Window   string `json:"window"`
			ResetsAt int64  `json:"resets_at"`
		} `json:"wait"`
		Task struct {
			Ref   string `json:"ref"`
			Title string `json:"title"`
			Tier  string `json:"tier"`
		} `json:"task"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &rows); err != nil {
		return nil, fmt.Errorf("hold list: %w", err)
	}
	out := []Hold{}
	for _, r := range rows {
		h := Hold{ID: r.ID, Ref: r.Task.Ref, Title: r.Task.Title, Tier: r.Task.Tier}
		if r.Wait.Kind == "fleet" {
			h.Fleet = true
		} else {
			h.Engine, h.Window, h.ResetsAt = r.Wait.Engine, r.Wait.Window, r.Wait.ResetsAt
		}
		out = append(out, h)
	}
	return out, nil
}

// Policy is a standing owner policy in force for a repo: the owner's own words
// (kind "text") or a named preset of grants.
type Policy struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Text   string   `json:"text,omitempty"`
	Grants []string `json:"grants,omitempty"`
}

// FetchPolicies lists the standing policies of the repo dir belongs to.
func FetchPolicies(ctx context.Context, run Runner, dir string) ([]Policy, error) {
	out, err := run(ctx, dir, "policy", "list", "--json")
	if err != nil {
		return nil, err
	}
	return DecodePolicies(out)
}

func DecodePolicies(b []byte) ([]Policy, error) {
	var rows []struct {
		Policy
		InForce *bool `json:"in_force"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &rows); err != nil {
		return nil, fmt.Errorf("policy list: %w", err)
	}
	out := []Policy{}
	for _, r := range rows {
		if r.InForce != nil && !*r.InForce {
			continue
		}
		out = append(out, r.Policy)
	}
	return out, nil
}

func checkSchema(v int) error {
	if v < SchemaMin || v > SchemaMax {
		return fmt.Errorf("unsupported crew dash schema_version %d", v)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func headLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
