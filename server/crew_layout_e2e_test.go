package server

import (
	"context"
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/noamsto/houston/crewview"
)

// A crew houston mints with `crew new` and creates with `crew init` is a
// layout-2 crew whatever CREW_LAYOUT says, with its meta.json written.
func TestMintedCrewIsLayout2(t *testing.T) {
	crewPath, err := exec.LookPath("crew")
	if err != nil {
		t.Skip("crew not on PATH: skipping the test that exercises the real crew layout")
	}
	t.Setenv("CREW_LAYOUT", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CREW_ID", "")
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	ctx := context.Background()
	run := crewview.ExecRunner(crewPath)
	id, err := crewview.NewCrewID(ctx, run, root)
	if err != nil {
		t.Fatalf("crew new: %v", err)
	}
	if _, err := crewview.InitCrew(ctx, run, root, id); err != nil {
		t.Fatalf("crew init %s: %v", id, err)
	}

	out, err := run(ctx, root, "where", "--json", "--crew", id)
	if err != nil {
		t.Fatalf("crew where: %v", err)
	}
	var where struct {
		CrewID string `json:"crew_id"`
		Layout int    `json:"layout"`
		Meta   *struct {
			Layout int    `json:"layout"`
			ID     string `json:"id"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(out, &where); err != nil {
		t.Fatalf("crew where output %q: %v", out, err)
	}
	if where.CrewID != id || where.Layout != 2 || where.Meta == nil || where.Meta.Layout != 2 || where.Meta.ID != id {
		t.Fatalf("crew where = %s; want layout 2 and meta for %s", out, id)
	}
}
