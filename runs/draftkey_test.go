package runs

import (
	"testing"

	"github.com/noamsto/houston/hub"
)

func TestDraftKeyFollowsHandoffLineage(t *testing.T) {
	tm := &TmuxRef{PaneID: "%1", Server: "9"}
	first := draftKeyOf(Run{Session: "a", Tmux: tm})
	successor := draftKeyOf(Run{Session: "b", Lineage: "a", Tmux: tm})
	if first != successor {
		t.Fatalf("handoff changed the draft key: %q vs %q", first, successor)
	}
	if other := draftKeyOf(Run{Session: "c", Tmux: tm}); other == first {
		t.Fatal("an unlinked session shares the key")
	}
}

func TestRunFromSessionViewLinksPredecessor(t *testing.T) {
	_, r := runFromSessionView(hubView("b", "a", "a"), "")
	if r.ContinuedFrom != "sess-a" || r.Lineage != "a" {
		t.Fatalf("run = %+v", r)
	}
	_, r = runFromSessionView(hubView("c", "", ""), "")
	if r.ContinuedFrom != "" {
		t.Fatalf("unlinked run continues %q", r.ContinuedFrom)
	}
}

func hubView(id, pred, lineage string) hub.SessionView {
	return hub.SessionView{SessionID: id, Predecessor: pred, Lineage: lineage, TmuxPane: "%1"}
}
