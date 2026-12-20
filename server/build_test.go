package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func getBuild(t *testing.T) buildInfo {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleBuild(rec, httptest.NewRequest("GET", "/api/build", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	var got buildInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestBuildStamped(t *testing.T) {
	buildRevision, buildSubject, buildTime = "abc1234", "fix the thing", "2026-12-20T10:00:00Z"
	t.Cleanup(func() { buildRevision, buildSubject, buildTime = "", "", "" })
	got := getBuild(t)
	if got.Revision != "abc1234" || got.Subject != "fix the thing" || got.Built != "2026-12-20T10:00:00Z" {
		t.Fatalf("got %+v", got)
	}
}

func TestBuildUnstampedIsDev(t *testing.T) {
	// `go test` binaries carry no vcs settings, so nothing stamps a revision.
	got := getBuild(t)
	if got.Revision != DevRevision || got.Subject != "" {
		t.Fatalf("got %+v, want dev", got)
	}
}
