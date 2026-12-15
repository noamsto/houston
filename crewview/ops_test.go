package crewview

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

const budgetFixture = `{
  "schema_version": 1, "view": "budget", "loaded": true, "now": 1000,
  "report": {
    "fetched_epoch": 900,
    "engines": {
      "claude": {"source": "oauth_usage", "plan_type": null, "unlimited": false,
        "spend_usd": null, "target_usd": null, "elapsed_pct": null, "projected_month_end_usd": null,
        "windows": [
          {"key": "5h", "used_pct": 28, "resets_at": 4000, "resets_in_s": 3000, "ahead_pts": null, "verdict": null},
          {"key": "7d", "used_pct": 29, "resets_at": 9000, "resets_in_s": 8000, "ahead_pts": -1, "verdict": null}
        ], "limit_reached": null, "projection": null},
      "cursor": {"source": "grok_usage", "plan_type": "Premium", "unlimited": false,
        "windows": [{"key": "7d", "used_pct": 100, "resets_at": 5000, "ahead_pts": 27,
          "verdict": "binding window; prefer a cheaper burn class or rotate engines"}],
        "limit_reached": {"reason": "plan usage at 100%", "resets_at": 5000}},
      "pi": {"source": "openrouter_key", "spend_usd": 35.04, "target_usd": 50, "target_source": "key_limit",
        "key_limit_usd": 50, "key_limit_remaining_usd": -0.5, "elapsed_pct": 46.5, "projected_month_end_usd": 75.4,
        "windows": [{"key": "month", "used_pct": 70.1, "resets_at": 7000, "ahead_pts": 24, "verdict": null}],
        "limit_reached": null, "projection": null,
        "workers": {"feat/x": {"provider": "p", "model": "m"}}},
      "agy": {"source": "agy_usage", "windows": [
        {"key": "7d", "pool": "gemini", "used_pct": 70.3, "resets_at": 6000, "ahead_pts": 35, "verdict": null}],
        "limit_reached": null},
      "codex": null
    }
  },
  "enabled": {"agy": true, "claude": true, "cursor": true, "pi": true, "codex": false},
  "warnings": ["cursor quota stale"], "error": null
}`

func TestDecodeUsage(t *testing.T) {
	u, err := DecodeUsage([]byte(budgetFixture))
	if err != nil {
		t.Fatal(err)
	}
	if u.FetchedAt != 900 || !slices.Equal(u.Warnings, []string{"cursor quota stale"}) {
		t.Fatalf("fetched %d warnings %v", u.FetchedAt, u.Warnings)
	}
	var names []string
	byName := map[string]Engine{}
	for _, e := range u.Engines {
		names = append(names, e.Name)
		byName[e.Name] = e
	}
	if !slices.Equal(names, []string{"agy", "claude", "codex", "cursor", "pi"}) {
		t.Fatalf("engines %v, want sorted union of report and enabled", names)
	}
	if c := byName["codex"]; c.Known || c.Enabled || c.Windows == nil {
		t.Errorf("codex = %+v, want unknown, disabled, empty windows", c)
	}
	claude := byName["claude"]
	if !claude.Known || claude.Spend != nil || len(claude.Windows) != 2 || claude.Windows[0].AheadPts != nil || *claude.Windows[1].AheadPts != -1 {
		t.Errorf("claude = %+v", claude)
	}
	cursor := byName["cursor"]
	if cursor.LimitReached != "plan usage at 100%" || cursor.LimitResetsAt != 5000 || cursor.Plan != "Premium" {
		t.Errorf("cursor = %+v", cursor)
	}
	if got := cursor.Windows[0].Verdict; got != "binding window; prefer a cheaper burn class or rotate engines" {
		t.Errorf("verdict %q, want crew's own text", got)
	}
	if byName["agy"].Windows[0].Pool != "gemini" {
		t.Errorf("agy pool lost: %+v", byName["agy"].Windows[0])
	}
	pi := byName["pi"].Spend
	if pi == nil || *pi.SpendUSD != 35.04 || *pi.ProjectedUSD != 75.4 || *pi.ElapsedPct != 46.5 {
		t.Fatalf("pi spend = %+v", pi)
	}
	if pi.TargetUSD == nil || *pi.TargetUSD != 50 || pi.TargetSource != "key_limit" {
		t.Errorf("target %v from %q, want crew's 50 from key_limit", pi.TargetUSD, pi.TargetSource)
	}
	if *pi.KeyLimitUSD != 50 || *pi.KeyLimitLeftUSD != -0.5 {
		t.Errorf("key limit %v left %v, want crew's 50 and -0.5", *pi.KeyLimitUSD, *pi.KeyLimitLeftUSD)
	}
	wire, _ := json.Marshal(u)
	if strings.Contains(string(wire), "workers") || strings.Contains(string(wire), "feat/x") {
		t.Errorf("pi's per-branch worker map leaked onto the wire: %s", wire)
	}
}

func TestDecodeUsageNullEnabled(t *testing.T) {
	doc := `{"schema_version":1,"report":{"engines":{"claude":{"windows":[]},"pi":{"windows":[]}}},"enabled":null}`
	u, err := DecodeUsage([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range u.Engines {
		if !e.Enabled {
			t.Errorf("%s disabled; crew's null enabled map means every engine is enabled", e.Name)
		}
	}
}

func TestDecodeUsageErrors(t *testing.T) {
	for name, doc := range map[string]string{
		"schema":   `{"schema_version":2,"report":null}`,
		"error":    `{"schema_version":1,"report":null,"error":"no cache yet\nmore"}`,
		"not json": `nope`,
	} {
		if _, err := DecodeUsage([]byte(doc)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	_, err := DecodeUsage([]byte(`{"schema_version":1,"report":null,"error":"no cache yet\nmore"}`))
	if strings.Contains(err.Error(), "more") {
		t.Errorf("error keeps more than the first line: %v", err)
	}
}

const fleetFixture = `{
  "schema_version": 1, "view": "fleet",
  "capacity": {"budget": 16, "weight": 8, "pending": 0, "free": 8, "load1": 1.87, "cores": 32, "load_over": false,
    "leads": [{"repo": "r", "branch": "b", "name": "n", "tier": "deep", "weight": 3}],
    "local_models": [{"id": "lemonade/Q", "max_concurrent": 1, "in_use": 0}],
    "engines": [{"engine": "cursor", "in_budget": false, "hot_windows": ["7d"], "limit_reached": true},
                {"engine": "pi", "in_budget": true, "hot_windows": null, "limit_reached": false}]},
  "hosts": [{"name": "mbp", "ssh": "mbp", "peer": false, "reach": {"source": "ssh", "online": false, "error": "ssh: connect\ndetail"}},
            {"name": "nas", "peer": false, "reach": {}}]
}`

func TestDecodeCapacity(t *testing.T) {
	c, hosts, err := DecodeCapacity([]byte(fleetFixture))
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		t.Fatal("no capacity")
	}
	if c.SlotBudget != 16 || c.SlotWeight != 8 || c.SlotFree != 8 || c.Cores == nil || *c.Cores != 32 || c.Load1 == nil || *c.Load1 != 1.87 {
		t.Errorf("capacity %+v", c)
	}
	if len(c.LocalModels) != 1 || c.LocalModels[0].MaxConcurrent != 1 {
		t.Errorf("local models %+v", c.LocalModels)
	}
	if len(c.Gates) != 2 || c.Gates[0].InBudget || !c.Gates[0].LimitReached || c.Gates[1].HotWindows == nil {
		t.Errorf("gates %+v", c.Gates)
	}
	if len(hosts) != 2 || hosts[0].Online == nil || *hosts[0].Online || hosts[0].Error != "ssh: connect" {
		t.Errorf("hosts %+v", hosts)
	}
	if hosts[1].Online != nil {
		t.Errorf("an unprobed host is unknown, not offline: %+v", hosts[1])
	}
}

// When crew's fleet status read fails, crew keeps the capacity object with
// null figures and names the failure in errors: that is no capacity, not a
// machine with zero slots.
func TestDecodeCapacityNullFigures(t *testing.T) {
	doc := `{"schema_version":1,"capacity":{"budget":null,"weight":null,"free":null,"load1":null,"cores":null,"load_over":null,"engines":[]},
	  "hosts":[{"name":"mbp","reach":{"online":true}}],"errors":["fleet status: exit 1\nmore"]}`
	c, hosts, err := DecodeCapacity([]byte(doc))
	if c != nil || err == nil || !strings.Contains(err.Error(), "fleet status: exit 1") || strings.Contains(err.Error(), "more") {
		t.Fatalf("capacity %+v err %v, want none and crew's first error line", c, err)
	}
	if len(hosts) != 1 || hosts[0].Online == nil || !*hosts[0].Online {
		t.Errorf("hosts %+v, want kept beside the capacity failure", hosts)
	}
}

func TestDecodeRunSettingsAllowlist(t *testing.T) {
	doc := `{"schema_version":1,"rows":[
	  {"path":["dispatcherAgent"],"value":"claude"},
	  {"path":["orchestratorDefaults","claude","model"],"value":"opus"},
	  {"path":["orchestratorDefaults","claude","effort"],"value":"high"},
	  {"path":["orchestratorDefaults","claude","autoCompact"],"value":400000},
	  {"path":["orchestratorDefaults","pi","model"],"value":"google/neon"},
	  {"path":["handoffWarnTokens"],"value":300000},
	  {"path":["enabledEngines","claude"],"value":true},
	  {"path":["enabledEngines","codex"],"value":false},
	  {"path":["openrouter","keyFile"],"value":"/run/secrets/openrouter_api_key"}
	]}`
	s, err := DecodeRunSettings([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if s.DispatcherAgent != "claude" || s.Model != "opus" || s.Effort != "high" || s.AutoCompact != 400000 || s.HandoffWarnTokens != 300000 {
		t.Errorf("settings %+v", s)
	}
	if !s.Engines["claude"] || s.Engines["codex"] || len(s.Engines) != 2 {
		t.Errorf("engines %v", s.Engines)
	}
	wire, _ := json.Marshal(s)
	if strings.Contains(string(wire), "secrets") || strings.Contains(string(wire), "neon") {
		t.Errorf("a path outside the allowlist reached the wire: %s", wire)
	}
}

func TestDecodeQueueHoldsPolicies(t *testing.T) {
	q, err := DecodeQueue([]byte(`[{"id":"1-2","task":{"ref":"2020","branch":null,"title":"review gate"},"after":["feat/a"]},{"id":"3-4","task":{"ref":"x","title":null},"after":null}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(q) != 2 || q[0].Title != "review gate" || q[0].Ref != "2020" || q[1].After == nil {
		t.Errorf("queue %+v", q)
	}

	h, err := DecodeHolds([]byte(`[
	  {"id":"h1","wait":{"engine":"claude","window":"5h","resets_at":5000},"task":{"ref":"#7","title":"t","tier":"deep","spec":"/secret/spec.md","model":"opus"}},
	  {"id":"h2","wait":{"kind":"fleet","weight":3},"task":{"ref":"#8","title":"u","tier":"standard"}}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[0].Engine != "claude" || h[0].Window != "5h" || h[0].ResetsAt != 5000 || h[0].Fleet || !h[1].Fleet || h[1].Engine != "" {
		t.Errorf("holds %+v", h)
	}
	if wire, _ := json.Marshal(h); strings.Contains(string(wire), "spec") {
		t.Errorf("hold spec path reached the wire: %s", wire)
	}

	p, err := DecodePolicies([]byte(`[
	  {"kind":"text","name":"night","text":"Merge on green.","by":"owner","tty":"/dev/pts/7","uid":1000,"host":"h"},
	  {"kind":"preset","name":"follow-ups","grants":["follow-ups"],"in_force":true},
	  {"kind":"preset","name":"old","grants":["x"],"in_force":false}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 2 || p[0].Text != "Merge on green." || !slices.Equal(p[1].Grants, []string{"follow-ups"}) {
		t.Errorf("policies %+v", p)
	}
	if wire, _ := json.Marshal(p); strings.Contains(string(wire), "pts") || strings.Contains(string(wire), "uid") {
		t.Errorf("policy provenance reached the wire: %s", wire)
	}
}

func TestFetchArgs(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, dir string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{dir}, args...))
		return []byte(`[]`), nil
	}
	ctx := context.Background()
	if _, err := FetchQueue(ctx, run, "/r", "17-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchHolds(ctx, run, "/r", "17-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchPolicies(ctx, run, "/repo"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"/r", "queue", "list", "--crew", "17-2", "--json"},
		{"/r", "hold", "list", "--crew", "17-2", "--json"},
		{"/repo", "policy", "list", "--json"},
	}
	if !slices.EqualFunc(calls, want, slices.Equal) {
		t.Errorf("calls %v, want %v", calls, want)
	}
	if _, err := FetchQueue(ctx, run, "/r", "--all"); err == nil {
		t.Error("a non-id crew reached crew's argv")
	}

	boom := errors.New("boom")
	failing := func(context.Context, string, ...string) ([]byte, error) { return nil, boom }
	if _, err := FetchUsage(ctx, failing, ""); !errors.Is(err, boom) {
		t.Errorf("FetchUsage error %v, want the runner's", err)
	}
}
