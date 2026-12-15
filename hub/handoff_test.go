package hub

import "testing"

func view(id, pane string, started, updated int64) SessionView {
	return SessionView{SessionID: id, TmuxPane: pane, TmuxServer: "1", StartedAt: started, UpdatedAt: updated}
}

func byID(vs []SessionView, id string) SessionView {
	for _, v := range vs {
		if v.SessionID == id {
			return v
		}
	}
	return SessionView{}
}

func TestLinkHandoffsSamePaneSuccessor(t *testing.T) {
	vs := []SessionView{view("a", "%1", 100, 200), view("b", "%1", 205, 300), view("c", "%1", 310, 400)}
	linkHandoffs(vs)
	if got := byID(vs, "b"); got.Predecessor != "a" || got.Lineage != "a" {
		t.Fatalf("b = %+v", got)
	}
	if got := byID(vs, "c"); got.Predecessor != "b" || got.Lineage != "a" {
		t.Fatalf("c = %+v", got)
	}
	if got := byID(vs, "a"); got.Predecessor != "" || got.Lineage != "" {
		t.Fatalf("a = %+v", got)
	}
}

func TestLinkHandoffsLinksWhileOldStillRunning(t *testing.T) {
	// The old session wrote after the new one started: still a handoff.
	vs := []SessionView{view("a", "%1", 100, 210), view("b", "%1", 205, 300)}
	linkHandoffs(vs)
	if got := byID(vs, "b"); got.Predecessor != "a" {
		t.Fatalf("b = %+v", got)
	}
}

func TestLinkHandoffsIgnoresOtherPaneAndServer(t *testing.T) {
	other := view("b", "%2", 205, 300)
	otherServer := view("c", "%1", 205, 300)
	otherServer.TmuxServer = "2"
	vs := []SessionView{view("a", "%1", 100, 200), other, otherServer}
	linkHandoffs(vs)
	if byID(vs, "b").Predecessor != "" || byID(vs, "c").Predecessor != "" {
		t.Fatalf("linked across pane/server: %+v", vs)
	}
}

func TestLinkHandoffsRespectsWindow(t *testing.T) {
	late := 200 + int64(HandoffWindow.Seconds()) + 1
	vs := []SessionView{view("a", "%1", 100, 200), view("b", "%1", late, late+10)}
	linkHandoffs(vs)
	if byID(vs, "b").Predecessor != "" {
		t.Fatalf("linked past the window: %+v", byID(vs, "b"))
	}
}

func TestLinkHandoffsNoSuccessorLeavesSessionAlone(t *testing.T) {
	vs := []SessionView{view("a", "%1", 100, 200), {SessionID: "p", StartedAt: 100}}
	linkHandoffs(vs)
	for _, v := range vs {
		if v.Predecessor != "" || v.Lineage != "" {
			t.Fatalf("unexpected link: %+v", v)
		}
	}
}

func TestLinkHandoffsKeepsAnExistingLink(t *testing.T) {
	// "a" was pruned; b's stored link must survive and c still chains to it.
	b := view("b", "%1", 205, 300)
	b.Predecessor, b.Lineage = "a", "a"
	vs := []SessionView{b, view("c", "%1", 310, 400)}
	linkHandoffs(vs)
	if got := byID(vs, "b"); got.Lineage != "a" {
		t.Fatalf("b = %+v", got)
	}
	if got := byID(vs, "c"); got.Predecessor != "b" || got.Lineage != "a" {
		t.Fatalf("c = %+v", got)
	}
}
