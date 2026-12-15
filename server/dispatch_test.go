package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noamsto/houston/tmux"
)

const (
	dispatchToken  = "dispatch-secret"
	dispatchOrigin = "http://good.example"
	dispatchHost   = "127.0.0.1:9090"

	// dispatchTestNewCrewID stands in for the real time.Now()/os.Getpid() mint
	// so tests can assert on the minted id and force a collision.
	dispatchTestNewCrewID = "1700000000-4242"
)

// stubDispatchRunner stands in for the real dispatch invocation. Its call
// count is the only way to prove a refusal happened before anything ran.
type stubDispatchRunner struct {
	mu     sync.Mutex
	calls  []dispatchExec
	result dispatchResult
}

// fakeWorkspaceLister satisfies workspaceLister without shelling out to tmux.
type fakeWorkspaceLister struct {
	wins   []tmux.WindowOptions
	panes  []tmux.PaneOptions
	winErr error
}

func (f *fakeWorkspaceLister) ListWindowOptions() ([]tmux.WindowOptions, error) {
	return f.wins, f.winErr
}

func (f *fakeWorkspaceLister) ListPaneOptions() ([]tmux.PaneOptions, error) {
	return f.panes, nil
}

func (s *stubDispatchRunner) run(_ context.Context, x dispatchExec) dispatchResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, x)
	return s.result
}

func (s *stubDispatchRunner) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *stubDispatchRunner) last(t *testing.T) dispatchExec {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		t.Fatal("runner was never called")
	}
	return s.calls[len(s.calls)-1]
}

// stubDispatchRepos wraps a canned repo list as the s.dispatchRepos field.
func stubDispatchRepos(repos []dispatchRepo, err error) func() ([]dispatchRepo, error) {
	return func() ([]dispatchRepo, error) { return repos, err }
}

// newDispatchTestRepo builds a dispatchRepo with the given crews, which
// newDispatchServer registers with the fake crew CLI.
func newDispatchTestRepo(t *testing.T, crewIDs ...string) dispatchRepo {
	t.Helper()
	return dispatchRepo{Path: "/repo", Name: "repo", Crews: crewIDs, commonDir: t.TempDir()}
}

// testServerPath is the global PATH the test tmux servers report.
const testServerPath = "/srv/bin"

// serverPathTmux answers only show-environment, as a tmux server whose
// global PATH is testServerPath.
func serverPathTmux(_ context.Context, args []string, _ ...string) (string, error) {
	if args[0] == "show-environment" {
		return "PATH=" + testServerPath, nil
	}
	return "", errors.New("unexpected tmux " + args[0])
}

// newDispatchServer wires the real gates the way New does, without touching
// disk or spawning tmux.
func newDispatchServer(t *testing.T, runner dispatchRunner, repos func() ([]dispatchRepo, error)) *Server {
	t.Helper()
	allowed := []string{dispatchOrigin}
	s := &Server{
		auth:            &authGate{token: dispatchToken, enabled: true, allowedOrigins: allowed},
		hosts:           deriveHosts(nil, allowed),
		repoReg:         newRepoRegistry(filepath.Join(t.TempDir(), "repos.json"), nil, gitCommonDir),
		dispatchEngines: func(context.Context, string) ([]string, error) { return []string{"claude"}, nil },
		dispatchModels:  func(context.Context, string) (dispatchModelSet, error) { return testDispatchModelSet(t), nil },
		dispatchAttach:  func(context.Context, string) (bool, error) { return true, nil },
		tmuxRun:         serverPathTmux,
		dispatchRunner:  runner,
		dispatchRepos:   repos,
		dispatchSlot:    make(chan struct{}, 1),
		dispatchTimeout: 5 * time.Second,
	}
	fc := installFakeCrew(s)
	if repos != nil {
		if rs, err := repos(); err == nil {
			for _, r := range rs {
				for _, id := range r.Crews {
					fc.add(id, 0, true)
				}
			}
		}
	}
	return s
}

func validDispatchRequest(repo dispatchRepo, crew string) dispatchRequest {
	return dispatchRequest{
		Repo:   repo.Path,
		Title:  "add widget",
		Tier:   "standard",
		Engine: "claude",
		Model:  "sonnet",
		Effort: "high",
		Plan:   "required",
		Crew:   crew,
	}
}

func dispatchRequestJSON(t *testing.T, req dispatchRequest) string {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func dispatchHTTPRequest(method, body string) *http.Request {
	path := "/api/dispatch"
	if method == "GET" {
		path = "/api/dispatch/options"
	}
	req := httptest.NewRequest(method, "http://"+dispatchHost+path, strings.NewReader(body))
	req.Host = dispatchHost
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	return req
}

func doDispatch(t *testing.T, s *Server, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func decodeDispatchResponse(t *testing.T, rec *httptest.ResponseRecorder) dispatchResponse {
	t.Helper()
	var body dispatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal %q: %v", rec.Body.String(), err)
	}
	return body
}

// Every field check happens before the runner is ever invoked.
func TestDispatchValidationFailures(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")

	cases := []struct {
		name string
		mut  func(*dispatchRequest)
	}{
		{"bad tier", func(r *dispatchRequest) { r.Tier = "epic" }},
		{"bad effort", func(r *dispatchRequest) { r.Effort = "ultra" }},
		{"bad plan", func(r *dispatchRequest) { r.Plan = "maybe" }},
		{"bad engine", func(r *dispatchRequest) { r.Engine = "gpt" }},
		{"model from another engine", func(r *dispatchRequest) { r.Model = "gpt-5.6-sol" }},
		{"empty title", func(r *dispatchRequest) { r.Title = "   " }},
		{"title too long", func(r *dispatchRequest) { r.Title = strings.Repeat("a", dispatchTitleMaxRunes+1) }},
		{"title flag injection --draft", func(r *dispatchRequest) { r.Title = "--draft" }},
		{"title flag injection -x", func(r *dispatchRequest) { r.Title = "-x" }},
		{"title equals resume", func(r *dispatchRequest) { r.Title = "resume" }},
		{"title numeric issue shape", func(r *dispatchRequest) { r.Title = "123" }},
		{"title hash issue shape", func(r *dispatchRequest) { r.Title = "#12" }},
		{"title linear issue shape", func(r *dispatchRequest) { r.Title = "ENG-12" }},
		{"title control char", func(r *dispatchRequest) { r.Title = "a\nb" }},
		{"title bidi override", func(r *dispatchRequest) { r.Title = "a\u202eb" }},
		{"title no ascii alnum", func(r *dispatchRequest) { r.Title = "שלום" }},
		{"title punctuation only", func(r *dispatchRequest) { r.Title = "!!!" }},
		{"issue bad shape", func(r *dispatchRequest) { r.Issue = "12; rm" }},
		{"issue flag shape", func(r *dispatchRequest) { r.Issue = "--pr" }},
		{"crew missing", func(r *dispatchRequest) { r.Crew = "" }},
		{"crew bad shape", func(r *dispatchRequest) { r.Crew = "abc" }},
		{"crew wrong case", func(r *dispatchRequest) { r.Crew = "New" }},
		{"crew trailing space", func(r *dispatchRequest) { r.Crew = "new " }},
		{"crew looks like new but isn't", func(r *dispatchRequest) { r.Crew = "newcrew" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubDispatchRunner{}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			req := validDispatchRequest(repo, repo.Crews[0])
			tc.mut(&req)

			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			if n := stub.count(); n != 0 {
				t.Errorf("runner called %d times, want 0", n)
			}
			if body := decodeDispatchResponse(t, rec); body.Error == "" {
				t.Errorf("error message is empty")
			}
		})
	}
}

// Repo and crew membership are checked against the freshly computed known-repo
// set, never stat'd or joined before they match.
func TestDispatchRepoAndCrewMembership(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	otherRepo := newDispatchTestRepo(t, "1700000000-999")

	cases := []struct {
		name string
		mut  func(*dispatchRequest)
	}{
		{"unknown repo", func(r *dispatchRequest) { r.Repo = "/nope" }},
		{"repo with .. cleans to unknown", func(r *dispatchRequest) { r.Repo = repo.Path + "/../nope" }},
		{"crew directory missing", func(r *dispatchRequest) { r.Crew = "1700000000-000" }},
		{"crew belongs to another repo", func(r *dispatchRequest) { r.Crew = otherRepo.Crews[0] }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubDispatchRunner{}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			req := validDispatchRequest(repo, repo.Crews[0])
			tc.mut(&req)

			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != http.StatusNotFound {
				t.Errorf("status %d, want 404 (body %s)", rec.Code, rec.Body.String())
			}
			if n := stub.count(); n != 0 {
				t.Errorf("runner called %d times, want 0", n)
			}
		})
	}
}

func TestDispatchBodyGates(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")

	t.Run("unknown JSON field", func(t *testing.T) {
		stub := &stubDispatchRunner{}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", `{"repo":"x","bogus":true}`))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status %d, want 400", rec.Code)
		}
		if n := stub.count(); n != 0 {
			t.Errorf("runner called %d times, want 0", n)
		}
	})

	t.Run("oversize spec", func(t *testing.T) {
		stub := &stubDispatchRunner{}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		req := validDispatchRequest(repo, repo.Crews[0])
		req.Spec = strings.Repeat("a", maxDispatchSpec+1)
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("status %d, want 413", rec.Code)
		}
		if n := stub.count(); n != 0 {
			t.Errorf("runner called %d times, want 0", n)
		}
	})

	t.Run("oversize body", func(t *testing.T) {
		stub := &stubDispatchRunner{}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		req := validDispatchRequest(repo, repo.Crews[0])
		req.Title = strings.Repeat("a", maxDispatchUploadBody)
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("status %d, want 413", rec.Code)
		}
		if n := stub.count(); n != 0 {
			t.Errorf("runner called %d times, want 0", n)
		}
	})

	// 405 is the mux's method pattern refusing the route, driven through the
	// full Handler() the way Step 5 wires it — not the bare handler func.
	t.Run("GET on the POST route", func(t *testing.T) {
		stub := &stubDispatchRunner{}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch", nil)
		req.Host = dispatchHost
		req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
		rec := doDispatch(t, s, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("status %d, want 405", rec.Code)
		}
		if n := stub.count(); n != 0 {
			t.Errorf("runner called %d times, want 0", n)
		}
	})
}

func TestDispatchHappyPath(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")

	cases := []struct {
		name     string
		issue    string
		wantArgv []string
	}{
		{
			"without issue", "",
			[]string{"dispatch", "standard", "sonnet", "--effort", "high", "--agent", "claude", "--plan", "required", "--crew-id", repo.Crews[0], "add widget"},
		},
		{
			"with issue", "42",
			[]string{"dispatch", "standard", "sonnet", "--effort", "high", "--agent", "claude", "--plan", "required", "--crew-id", repo.Crews[0], "42", "add widget"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: worker:feat/1-add-widget#s1\n"}}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			req := validDispatchRequest(repo, repo.Crews[0])
			req.Issue = tc.issue
			req.Spec = "do the thing"

			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
			}
			body := decodeDispatchResponse(t, rec)
			if body.WorkerID != "worker:feat/1-add-widget#s1" {
				t.Errorf("worker_id = %q", body.WorkerID)
			}
			if body.Branch != "feat/1-add-widget" {
				t.Errorf("branch = %q", body.Branch)
			}
			if body.Crew != repo.Crews[0] {
				t.Errorf("crew = %q, want %q", body.Crew, repo.Crews[0])
			}

			got := stub.last(t)
			if !slices.Equal(got.Argv, tc.wantArgv) {
				t.Errorf("argv = %q, want %q", got.Argv, tc.wantArgv)
			}
			if got.Dir != repo.Path {
				t.Errorf("dir = %q, want %q", got.Dir, repo.Path)
			}
			if got.Spec != "do the thing" {
				t.Errorf("spec = %q, want %q", got.Spec, "do the thing")
			}
		})
	}
}

func TestDispatchPlanDefaultsToRequired(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: worker:feat/1-x#s1\n"}}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	req := validDispatchRequest(repo, repo.Crews[0])
	req.Plan = ""

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	got := stub.last(t)
	i := slices.Index(got.Argv, "--plan")
	if i < 0 || i+1 >= len(got.Argv) || got.Argv[i+1] != "required" {
		t.Errorf("argv %q missing --plan required", got.Argv)
	}
}

func TestDispatchExecOutcomes(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")

	cases := []struct {
		name   string
		result dispatchResult
		want   int
		check  func(t *testing.T, body dispatchResponse)
	}{
		{
			"non-zero exit", dispatchResult{ExitCode: 3, Stderr: "tier/model mismatch", Stdout: "some output"},
			http.StatusUnprocessableEntity,
			func(t *testing.T, b dispatchResponse) {
				if b.Error != "tier/model mismatch" {
					t.Errorf("error = %q", b.Error)
				}
				if b.Output != "some output" {
					t.Errorf("output = %q", b.Output)
				}
			},
		},
		{
			"missing binary", dispatchResult{Err: &exec.Error{Name: "dispatch", Err: exec.ErrNotFound}},
			http.StatusBadGateway,
			func(t *testing.T, b dispatchResponse) {
				if !strings.Contains(b.Error, "dispatch") {
					t.Errorf("error = %q", b.Error)
				}
			},
		},
		{
			"exit 0 without worker_id", dispatchResult{Stdout: "nothing useful"},
			http.StatusBadGateway,
			func(t *testing.T, b dispatchResponse) {
				if b.Output != "nothing useful" {
					t.Errorf("output = %q", b.Output)
				}
			},
		},
		{
			"timeout without worker_id", dispatchResult{Err: context.DeadlineExceeded},
			http.StatusGatewayTimeout,
			func(t *testing.T, b dispatchResponse) {
				if b.WorkerID != "" {
					t.Errorf("worker_id = %q, want empty", b.WorkerID)
				}
			},
		},
		{
			"timeout with worker_id already printed",
			dispatchResult{Err: context.DeadlineExceeded, Stdout: "worker_id: worker:feat/2-x#s2\n"},
			http.StatusGatewayTimeout,
			func(t *testing.T, b dispatchResponse) {
				if b.WorkerID != "worker:feat/2-x#s2" {
					t.Errorf("worker_id = %q", b.WorkerID)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubDispatchRunner{result: tc.result}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			req := validDispatchRequest(repo, repo.Crews[0])

			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
			tc.check(t, decodeDispatchResponse(t, rec))
		})
	}
}

func TestDispatchConcurrencyCap(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	s.dispatchSlot <- struct{}{} // pre-fill: simulates another dispatch in flight

	req := validDispatchRequest(repo, repo.Crews[0])
	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429 (body %s)", rec.Code, rec.Body.String())
	}
	if n := stub.count(); n != 0 {
		t.Errorf("runner called %d times, want 0", n)
	}
}

// TestDispatchNewCrew drives crew:"new" through every runner outcome: the
// crew is minted through `crew init` and stays (houston never deletes a
// crew), so every outcome reports it.
func TestDispatchNewCrew(t *testing.T) {
	cases := []struct {
		name       string
		result     dispatchResult
		wantStatus int
	}{
		{"success", dispatchResult{Stdout: "worker_id: worker:feat/1-x#s1\n"}, http.StatusOK},
		{"exit 1", dispatchResult{ExitCode: 1, Stderr: "nope"}, http.StatusUnprocessableEntity},
		{"runner err", dispatchResult{Err: &exec.Error{Name: "dispatch", Err: exec.ErrNotFound}}, http.StatusBadGateway},
		{"deadline", dispatchResult{Err: context.DeadlineExceeded}, http.StatusGatewayTimeout},
		{"exit 0 no worker_id", dispatchResult{Stdout: "nothing useful"}, http.StatusBadGateway},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newDispatchTestRepo(t)

			stub := &stubDispatchRunner{result: tc.result}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			req := validDispatchRequest(repo, dispatchNewCrew)

			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}

			fc := crewOf(t, s)
			if !fc.has(dispatchTestNewCrewID) {
				t.Errorf("crew %s was not minted through crew init", dispatchTestNewCrewID)
			}
			if got := fc.called("new"); len(got) != 1 {
				t.Errorf("crew new calls = %v, want one", got)
			}
			if got := fc.called("init"); len(got) != 1 || got[0][1] != dispatchTestNewCrewID {
				t.Errorf("crew init calls = %v, want one for %s", got, dispatchTestNewCrewID)
			}

			if body := decodeDispatchResponse(t, rec); body.Crew != dispatchTestNewCrewID {
				t.Errorf("crew = %q, want %q", body.Crew, dispatchTestNewCrewID)
			}

			if n := stub.count(); n != 1 {
				t.Fatalf("runner called %d times, want 1", n)
			}
			got := stub.last(t)
			i := slices.Index(got.Argv, "--crew-id")
			if i < 0 || i+1 >= len(got.Argv) || got.Argv[i+1] != dispatchTestNewCrewID {
				t.Errorf("argv %q missing --crew-id %s", got.Argv, dispatchTestNewCrewID)
			}
			if slices.Contains(got.Argv, dispatchNewCrew) {
				t.Errorf("argv %q must never contain %q", got.Argv, dispatchNewCrew)
			}
		})
	}
}

// TestDispatchExistingCrewFailureKeepsCrew proves a 422 for a client-supplied
// (not minted) crew still returns that crew id, since the crew itself
// existed before the request and isn't touched by the failure.
func TestDispatchExistingCrewFailureKeepsCrew(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{result: dispatchResult{ExitCode: 1, Stderr: "nope"}}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	req := validDispatchRequest(repo, repo.Crews[0])

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422 (body %s)", rec.Code, rec.Body.String())
	}

	body := decodeDispatchResponse(t, rec)
	if body.Crew != repo.Crews[0] {
		t.Errorf("crew = %q, want %q", body.Crew, repo.Crews[0])
	}
}

// TestDispatchNewCrewTwiceGetsDistinctCrews proves two sequential "new crew"
// dispatches each mint their own crew: crew new owns uniqueness, so there is
// no same-second 409.
func TestDispatchNewCrewTwiceGetsDistinctCrews(t *testing.T) {
	repo := newDispatchTestRepo(t)
	stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: w1\n"}}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	req := validDispatchRequest(repo, dispatchNewCrew)

	crews := make([]string, 0, 2)
	for range 2 {
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		crews = append(crews, decodeDispatchResponse(t, rec).Crew)
	}
	if crews[0] != dispatchTestNewCrewID || crews[1] == "" || crews[0] == crews[1] {
		t.Errorf("crews = %v, want two distinct ids starting with %s", crews, dispatchTestNewCrewID)
	}
	fc := crewOf(t, s)
	if got := fc.called("new"); len(got) != 2 {
		t.Errorf("crew new calls = %v, want 2", got)
	}
	if got := fc.called("init"); len(got) != 2 || got[0][1] != crews[0] || got[1][1] != crews[1] {
		t.Errorf("crew init calls = %v, want one per minted id %v", got, crews)
	}
}

func TestHandleDispatchOptions(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	s := newDispatchServer(t, nil, stubDispatchRepos([]dispatchRepo{repo}, nil))

	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	var opts dispatchOptions
	if err := json.Unmarshal(rec.Body.Bytes(), &opts); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(opts.Repos) != 1 || opts.Repos[0].Path != repo.Path {
		t.Errorf("repos = %+v", opts.Repos)
	}
	if len(opts.Tiers) == 0 || len(opts.Efforts) == 0 || len(opts.Plans) == 0 {
		t.Errorf("expected non-empty tiers/efforts/plans")
	}
	if len(opts.EngineOrder) == 0 || len(opts.Engines) == 0 {
		t.Errorf("expected non-empty engines/engine_order")
	}
	if got := opts.TierModels["claude"]["standard"]; got != "sonnet" {
		t.Errorf("tier_models.claude.standard = %q, want %q", got, "sonnet")
	}
	if got := opts.TierModels["claude"]["trivial"]; got != "haiku" {
		t.Errorf("tier_models.claude.trivial = %q, want haiku", got)
	}
}

func TestHandleDispatchOptionsAttach(t *testing.T) {
	for _, want := range []bool{true, false} {
		s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
		s.dispatchAttach = func(context.Context, string) (bool, error) { return want, nil }

		req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
		req.Host = dispatchHost
		req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
		rec := doDispatch(t, s, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got, ok := raw["dispatch_attach"]; !ok || got != want {
			t.Errorf("dispatch_attach = %v (present %v), want %v", got, ok, want)
		}
		if got, ok := raw["dispatcher_attach"]; !ok || got != true {
			t.Errorf("dispatcher_attach = %v (present %v), want true", got, ok)
		}
	}
}

func TestHandleDispatchOptionsRepoListFailure(t *testing.T) {
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, errors.New("tmux unreachable")))

	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
}

// listDispatchRepos collapses a repo's worktrees to one entry, skips bare or
// unresolvable roots, and lists crews newest-first by numeric prefix.
func TestListDispatchRepos(t *testing.T) {
	tmp := t.TempDir()
	mainRoot := filepath.Join(tmp, "repo")
	worktreeRoot := filepath.Join(tmp, "repo-wt")
	commonDir := filepath.Join(mainRoot, ".git")
	if err := os.MkdirAll(commonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bareRoot := filepath.Join(tmp, "bare")

	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{
		{GitRoot: mainRoot},
		{GitRoot: worktreeRoot}, // same repo (shared common dir) -> collapses
		{GitRoot: bareRoot},     // unresolvable -> skipped
		{GitRoot: ""},           // no repo -> skipped
	}}
	lookup := func(root string) (string, error) {
		if root == mainRoot || root == worktreeRoot {
			return commonDir, nil
		}
		return "", errors.New("not a repo")
	}

	crewsOf := func(repo string) ([]string, []string) {
		if repo != mainRoot {
			t.Errorf("crews asked for %q, want %q", repo, mainRoot)
		}
		return []string{"1700000002-1", "1700000001-1"}, []string{"1700000001-1"}
	}
	repos, err := listDispatchRepos(lister, lookup, nil, crewsOf)
	if err != nil {
		t.Fatalf("listDispatchRepos: %v", err)
	}
	if len(repos) != 1 {
		t.Fatalf("repos = %+v, want 1", repos)
	}
	if repos[0].Path != mainRoot {
		t.Errorf("path = %q, want %q", repos[0].Path, mainRoot)
	}
	if repos[0].Name != "repo" {
		t.Errorf("name = %q, want %q", repos[0].Name, "repo")
	}
	wantCrews := []string{"1700000002-1", "1700000001-1"}
	if !slices.Equal(repos[0].Crews, wantCrews) {
		t.Errorf("crews = %q, want %q", repos[0].Crews, wantCrews)
	}
	wantHome := []string{"1700000001-1"}
	if !slices.Equal(repos[0].Home, wantHome) {
		t.Errorf("home = %q, want %q", repos[0].Home, wantHome)
	}
}

func TestListDispatchReposMissingCrewsDirIsEmptyNotNil(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "repo")
	commonDir := filepath.Join(root, ".git")
	if err := os.MkdirAll(commonDir, 0o755); err != nil {
		t.Fatal(err)
	}

	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: root}}}
	lookup := func(string) (string, error) { return commonDir, nil }

	repos, err := listDispatchRepos(lister, lookup, nil, nil)
	if err != nil {
		t.Fatalf("listDispatchRepos: %v", err)
	}
	if repos[0].Crews == nil {
		t.Fatal("crews is nil, want an empty non-nil slice")
	}
	if len(repos[0].Crews) != 0 {
		t.Errorf("crews = %q, want empty", repos[0].Crews)
	}
}

func TestListDispatchReposHomeEmptyNotNil(t *testing.T) {
	s := &Server{}
	fc := installFakeCrew(s)
	fc.add("1700000002-1", 0, false)
	fc.add("1700000001-1", 0, false)
	root := t.TempDir()
	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: root}}}
	lookup := func(string) (string, error) { return filepath.Join(root, ".git"), nil }

	repos, err := listDispatchRepos(lister, lookup, nil, s.repoCrews)
	if err != nil {
		t.Fatalf("listDispatchRepos: %v", err)
	}
	if repos[0].Home == nil {
		t.Fatal("home is nil, want an empty non-nil slice")
	}
	if len(repos[0].Home) != 0 {
		t.Errorf("home = %q, want empty", repos[0].Home)
	}
}

// repoCrews lists a repo's crews through `crew crews`, newest first by the
// numeric prefix of the id, skipping ids that are not a crew's shape, with
// the homed subset from `--home`; a crew that cannot answer lists none.
func TestRepoCrews(t *testing.T) {
	s := &Server{}
	fc := installFakeCrew(s)
	fc.add("1700000001-1", 0, true)
	fc.add("1700000002-1", 0, false)
	fc.add("1700000002-0", 0, true)
	fc.add("not-a-crew-id", 0, true)

	crews, home := s.repoCrews("/repo")
	if want := []string{"1700000002-1", "1700000002-0", "1700000001-1"}; !slices.Equal(crews, want) {
		t.Errorf("crews = %q, want %q", crews, want)
	}
	if want := []string{"1700000002-0", "1700000001-1"}; !slices.Equal(home, want) {
		t.Errorf("home = %q, want %q", home, want)
	}
	if got := fc.called("crews"); len(got) != 2 || len(got[0]) != 1 || !slices.Equal(got[1], []string{"crews", "--home"}) {
		t.Errorf("crew crews calls = %v, want a plain call and a --home call", got)
	}

	fc.listErr = errors.New("boom")
	crews, home = s.repoCrews("/repo")
	if crews == nil || home == nil || len(crews) != 0 || len(home) != 0 {
		t.Errorf("failing crew: crews %v home %v, want empty non-nil", crews, home)
	}
	if c, h := (&Server{}).repoCrews("/repo"); c == nil || h == nil || len(c) != 0 || len(h) != 0 {
		t.Errorf("no crew CLI: crews %v home %v, want empty non-nil", c, h)
	}
}

func TestListDispatchReposListerError(t *testing.T) {
	lister := &fakeWorkspaceLister{winErr: errors.New("tmux unreachable")}
	_, err := listDispatchRepos(lister, gitCommonDir, nil, nil)
	if err == nil {
		t.Fatal("expected an error when the lister fails")
	}
}

func TestListDispatchReposUnionsRegistry(t *testing.T) {
	tmp := realTempDir(t)
	tmuxRepo := fakeRepo(t, filepath.Join(tmp, "tmux-repo"))
	regRepo := fakeRepo(t, filepath.Join(tmp, "reg-repo"))
	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: tmuxRepo}}}
	lookup := func(root string) (string, error) { return filepath.Join(root, ".git"), nil }

	repos, err := listDispatchRepos(lister, lookup, []string{regRepo}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 2 {
		t.Fatalf("repos = %+v, want 2", repos)
	}
	// sorted by name: reg-repo, tmux-repo
	if repos[0].Path != regRepo || !repos[0].Registered {
		t.Errorf("repos[0] = %+v, want registered %s", repos[0], regRepo)
	}
	if repos[1].Path != tmuxRepo || repos[1].Registered {
		t.Errorf("repos[1] = %+v, want unregistered %s", repos[1], tmuxRepo)
	}
}

func TestListDispatchReposDedupesSymlinkedTmuxRoot(t *testing.T) {
	tmp := realTempDir(t)
	realRepo := fakeRepo(t, filepath.Join(tmp, "real", "repo"))
	symlink(t, filepath.Join(tmp, "real"), filepath.Join(tmp, "link"))
	viaLink := filepath.Join(tmp, "link", "repo")
	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: viaLink}}}
	lookup := func(root string) (string, error) { return filepath.Join(root, ".git"), nil }

	repos, err := listDispatchRepos(lister, lookup, []string{realRepo}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 {
		t.Fatalf("repos = %+v, want 1", repos)
	}
	if repos[0].Path != realRepo || !repos[0].Registered {
		t.Errorf("repo = %+v, want registered %s", repos[0], realRepo)
	}
}

func TestListDispatchReposSkipsUnresolvableTmuxRepo(t *testing.T) {
	gone := filepath.Join(realTempDir(t), "gone")
	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: gone}}}
	lookup := func(root string) (string, error) { return filepath.Join(root, ".git"), nil }

	repos, err := listDispatchRepos(lister, lookup, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 0 {
		t.Errorf("repos = %+v, want none", repos)
	}
}

func TestListDispatchReposRegistryOnlyRepoCarriesCrewsAndHome(t *testing.T) {
	repo := fakeRepo(t, filepath.Join(realTempDir(t), "reg-repo"))
	crewsOf := func(string) ([]string, []string) {
		return []string{"1700000002-1", "1700000001-1"}, []string{"1700000001-1"}
	}
	lookup := func(root string) (string, error) { return filepath.Join(root, ".git"), nil }

	repos, err := listDispatchRepos(&fakeWorkspaceLister{}, lookup, []string{repo}, crewsOf)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 {
		t.Fatalf("repos = %+v, want 1", repos)
	}
	if want := []string{"1700000002-1", "1700000001-1"}; !slices.Equal(repos[0].Crews, want) {
		t.Errorf("crews = %q, want %q", repos[0].Crews, want)
	}
	if want := []string{"1700000001-1"}; !slices.Equal(repos[0].Home, want) {
		t.Errorf("home = %q, want %q", repos[0].Home, want)
	}
	if repos[0].commonDir != filepath.Join(repo, ".git") {
		t.Errorf("commonDir = %q", repos[0].commonDir)
	}
}

// Registry paths are already resolved main checkouts: the options GET must
// not spawn a git per registry entry.
func TestListDispatchReposSkipsCommonDirForRegistry(t *testing.T) {
	tmp := realTempDir(t)
	tmuxRepo := fakeRepo(t, filepath.Join(tmp, "tmux-repo"))
	regRepo := fakeRepo(t, filepath.Join(tmp, "reg-repo"))
	lister := &fakeWorkspaceLister{wins: []tmux.WindowOptions{{GitRoot: tmuxRepo}}}
	var looked []string
	lookup := func(root string) (string, error) {
		looked = append(looked, root)
		return filepath.Join(root, ".git"), nil
	}

	repos, err := listDispatchRepos(lister, lookup, []string{regRepo, tmuxRepo}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(looked, []string{tmuxRepo}) {
		t.Errorf("commonDir called for %q, want only the tmux root", looked)
	}
	if len(repos) != 2 || !repos[0].Registered || !repos[1].Registered {
		t.Fatalf("repos = %+v, want both registered", repos)
	}
	if repos[0].commonDir != filepath.Join(regRepo, ".git") {
		t.Errorf("registry commonDir = %q", repos[0].commonDir)
	}
}

func getDispatchOptions(t *testing.T, s *Server) dispatchOptions {
	t.Helper()
	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var opts dispatchOptions
	if err := json.Unmarshal(rec.Body.Bytes(), &opts); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return opts
}

func TestHandleDispatchOptionsRepoRootsAndEngines(t *testing.T) {
	root := realTempDir(t)
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	s.repoReg = newRepoRegistry(filepath.Join(realTempDir(t), "repos.json"), []string{root}, gitCommonDir)
	s.dispatchEngines = func(_ context.Context, serverPath string) ([]string, error) {
		if serverPath != testServerPath {
			t.Errorf("engines lookup got server PATH %q, want %q", serverPath, testServerPath)
		}
		return []string{"pi", "claude", "bogus"}, nil
	}
	s.dispatchModels = fakeModels(testDispatchModelSet(t), nil, nil)

	opts := getDispatchOptions(t, s)
	if !slices.Equal(opts.RepoRoots, []string{root}) {
		t.Errorf("repo_roots = %q, want [%s]", opts.RepoRoots, root)
	}
	if want := []string{"claude", "pi", "bogus"}; !slices.Equal(opts.DispatcherEngines, want) {
		t.Errorf("dispatcher_engines = %q, want the tier map's order then the remaining --engines lines %q", opts.DispatcherEngines, want)
	}
	if opts.DispatcherEnginesError != "" {
		t.Errorf("dispatcher_engines_error = %q, want empty", opts.DispatcherEnginesError)
	}
}

func TestHandleDispatchOptionsEnginesErrorAndEmptyArraysNeverNull(t *testing.T) {
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	s.dispatchEngines = func(context.Context, string) ([]string, error) { return nil, errors.New("dispatch not found") }

	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if got := string(raw["dispatcher_engines"]); got != "[]" {
		t.Errorf("dispatcher_engines = %s, want []", got)
	}
	if got := string(raw["repo_roots"]); got != "[]" {
		t.Errorf("repo_roots = %s, want []", got)
	}
	if got := string(raw["dispatcher_engines_error"]); got != `"dispatch not found"` {
		t.Errorf("dispatcher_engines_error = %s", got)
	}
}

// newRememberFixture dispatches against a real main checkout under a registry
// root, since Add only accepts those.
func newRememberFixture(t *testing.T, runner dispatchRunner) (*Server, dispatchRepo, dispatchRequest) {
	t.Helper()
	requireGit(t)
	root := realTempDir(t)
	path := gitInit(t, filepath.Join(root, "proj"))
	repo := newDispatchTestRepo(t, "1700000000-123")
	repo.Path = path
	s := newDispatchServer(t, runner, stubDispatchRepos([]dispatchRepo{repo}, nil))
	s.repoReg = newRepoRegistry(filepath.Join(realTempDir(t), "repos.json"), []string{root}, gitCommonDir)
	return s, repo, validDispatchRequest(repo, repo.Crews[0])
}

func TestDispatchRemembersRepoOnSuccess(t *testing.T) {
	stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: worker:feat/1-x#s1\n"}}
	s, repo, req := newRememberFixture(t, stub.run)

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if !s.repoReg.Has(repo.Path) {
		t.Errorf("registry does not hold %s after a successful dispatch", repo.Path)
	}
}

func TestDispatchDoesNotRememberRepoOnFailure(t *testing.T) {
	stub := &stubDispatchRunner{result: dispatchResult{ExitCode: 1, Stderr: "budget exceeded"}}
	s, repo, req := newRememberFixture(t, stub.run)

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422 (body %s)", rec.Code, rec.Body.String())
	}
	if s.repoReg.Has(repo.Path) {
		t.Errorf("registry holds %s after a failed dispatch", repo.Path)
	}
}

// TestDispatchServerPathFallsBackWithWarning: the worker and options
// endpoints keep houston's PATH when tmux can't name its own, but say so.
func TestDispatchServerPathFallsBackWithWarning(t *testing.T) {
	logs := captureServerLogs(t)
	var got []string
	runner := func(_ context.Context, x dispatchExec) dispatchResult {
		got = append(got, x.ServerPath)
		return dispatchResult{Stdout: "worker_id: worker:feat/1-x#s1"}
	}
	repo := newDispatchTestRepo(t, "1700000000-123")
	s := newDispatchServer(t, runner, stubDispatchRepos([]dispatchRepo{repo}, nil))
	if rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, "1700000000-123")))); rec.Code != http.StatusOK {
		t.Fatalf("status %d (body %s)", rec.Code, rec.Body.String())
	}

	s.tmuxRun = func(context.Context, []string, ...string) (string, error) { return "-PATH", nil }
	s.dispatchEngines = func(_ context.Context, serverPath string) ([]string, error) {
		got = append(got, serverPath)
		return []string{"claude"}, nil
	}
	getDispatchOptions(t, s)
	if rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, "1700000000-123")))); rec.Code != http.StatusOK {
		t.Fatalf("status %d (body %s)", rec.Code, rec.Body.String())
	}

	if want := []string{testServerPath, "", "", ""}; !slices.Equal(got, want) {
		t.Errorf("server PATHs = %q, want %q", got, want)
	}
	if n := strings.Count(logs.String(), "tmux server PATH unavailable"); n != 2 {
		t.Errorf("%d fallback warnings, want one per request (2):\n%s", n, logs)
	}
}

// readDispatchFixture reads a file under testdata/dispatch.
func readDispatchFixture(t testing.TB, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "dispatch", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// testDispatchModelSet is the real `dispatch --models --json` run in
// testdata/dispatch/models.json, parsed.
func testDispatchModelSet(t testing.TB) dispatchModelSet {
	t.Helper()
	set, err := parseDispatchModels(readDispatchFixture(t, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestParseDispatchModelsRealRun(t *testing.T) {
	set := testDispatchModelSet(t)
	if want := []string{"claude", "pi"}; !slices.Equal(set.EngineOrder, want) {
		t.Fatalf("engine order = %q, want %q", set.EngineOrder, want)
	}

	var raw dispatchModelsJSON
	if err := json.Unmarshal(readDispatchFixture(t, "models.json"), &raw); err != nil {
		t.Fatal(err)
	}
	for engine, e := range raw.Engines {
		for tier, rt := range e.Tiers {
			got := set.Tiers[engine][tier]
			var want []string
			for _, m := range rt.Models {
				if dispatchLiteralModelRe.MatchString(m) {
					want = append(want, m)
				}
			}
			if !slices.Equal(got.Models, want) {
				t.Errorf("%s/%s models = %q, want %q", engine, tier, got.Models, want)
			}
			if rt.Default != nil && got.Default != *rt.Default {
				t.Errorf("%s/%s default = %q, want %q", engine, tier, got.Default, *rt.Default)
			}
			if got.Default != "" && set.TierModels[engine][tier] != got.Default {
				t.Errorf("%s/%s tier_models = %q, want the default", engine, tier, set.TierModels[engine][tier])
			}
			for _, m := range got.Models {
				if strings.ContainsAny(m, "*?[") {
					t.Errorf("%s/%s offers non-literal %q", engine, tier, m)
				}
			}
		}
	}

	if got := set.Tiers["claude"]["trivial"].Default; got != "haiku" {
		t.Errorf("claude trivial default = %q, want haiku", got)
	}
	if slices.Contains(set.Tiers["claude"]["standard"].Models, "fable") {
		t.Error("fable offered outside the deep tier")
	}
	if !slices.Contains(set.Tiers["claude"]["deep"].Models, "fable") {
		t.Error("fable missing from the deep tier")
	}
	for _, tier := range dispatchTiers {
		if slices.Contains(set.Tiers["pi"][tier].Models, "google/gemini-4-hydrogen") {
			t.Errorf("pi/%s offers a model whose condition is unmet", tier)
		}
	}
	if !slices.Contains(set.Engines["claude"], "fable") || !slices.Contains(set.Engines["claude"], "haiku") {
		t.Errorf("claude union = %q", set.Engines["claude"])
	}
}

// models_trial.json is hand-derived, not a real run: the real tier map has no
// trial model, a non-literal default, a literal default missing from its
// list or an unusable engine.
func TestParseDispatchModelsTrialAndOrder(t *testing.T) {
	set, err := parseDispatchModels(readDispatchFixture(t, "models_trial.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pi", "claude"}; !slices.Equal(set.EngineOrder, want) {
		t.Errorf("engine order = %q, want the document order %q", set.EngineOrder, want)
	}
	pi := set.Tiers["pi"]["standard"]
	if want := (dispatchTierModels{Models: []string{"openrouter/m/one", "openrouter/m/trial-1"}, Trial: "openrouter/m/trial-1"}); !reflect.DeepEqual(pi, want) {
		t.Errorf("pi standard = %+v, want %+v (glob/regex/unsafe entries dropped, trial appended, glob default dropped)", pi, want)
	}
	if got := set.TierModels["pi"]["standard"]; got != "openrouter/m/one" {
		t.Errorf("pi standard tier_models = %q, want the first model", got)
	}
	piDeep := set.Tiers["pi"]["deep"]
	if want := (dispatchTierModels{Default: "openrouter/m/unlisted", Models: []string{"openrouter/m/unlisted", "openrouter/m/one"}}); !reflect.DeepEqual(piDeep, want) {
		t.Errorf("pi deep = %+v, want %+v (a literal default not listed is prepended)", piDeep, want)
	}
	if got := set.TierModels["pi"]["deep"]; got != "openrouter/m/unlisted" {
		t.Errorf("pi deep tier_models = %q, want the default", got)
	}
	if !slices.Contains(set.Engines["pi"], "openrouter/m/unlisted") {
		t.Errorf("pi union = %q, want it to include the unlisted default", set.Engines["pi"])
	}
	triv := set.Tiers["claude"]["trivial"]
	if want := (dispatchTierModels{Default: "haiku", Trial: "haiku", Models: []string{"haiku"}}); !reflect.DeepEqual(triv, want) {
		t.Errorf("claude trivial = %+v, want %+v (a trial already listed is not duplicated)", triv, want)
	}
	if _, ok := set.Tiers["claude"]["standard"]; ok {
		t.Error("absent tier invented")
	}
	if _, ok := set.Engines["bad engine"]; ok {
		t.Error("unsafe engine id kept")
	}
	if _, ok := set.Engines["empty"]; ok {
		t.Error("engine with no literal model kept")
	}
	if !slices.Equal(set.EngineOrder, []string{"pi", "claude"}) {
		t.Errorf("engine order = %q", set.EngineOrder)
	}
}

func TestParseDispatchModelsGarbage(t *testing.T) {
	for _, raw := range []string{"", "not json", `{"engines":`, `{}`, `{"engines":{}}`, `{"engines":{"bogus":{}}}`, `{"engines":{"claude":{"tiers":{"deep":{"models":["*"]}}}}}`, `{"engines":{"-x":{"models":["a"]}}}`} {
		if _, err := parseDispatchModels([]byte(raw)); err == nil {
			t.Errorf("parse(%q) succeeded, want error", raw)
		}
	}
}

func fakeModels(set dispatchModelSet, err error, calls *int) func(context.Context, string) (dispatchModelSet, error) {
	return func(_ context.Context, serverPath string) (dispatchModelSet, error) {
		if calls != nil {
			*calls++
		}
		return set, err
	}
}

func TestHandleDispatchOptionsUsesDispatchModels(t *testing.T) {
	calls := 0
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	s.dispatchModels = fakeModels(testDispatchModelSet(t), nil, &calls)

	opts := getDispatchOptions(t, s)
	if calls != 1 {
		t.Errorf("dispatch --models ran %d times for one request, want 1", calls)
	}
	if want := []string{"claude", "pi"}; !slices.Equal(opts.EngineOrder, want) {
		t.Errorf("engine_order = %q, want %q", opts.EngineOrder, want)
	}
	if !slices.Equal(opts.Engines["claude"], []string{"opus", "sonnet", "haiku", "fable"}) {
		t.Errorf("engines.claude = %q", opts.Engines["claude"])
	}
	if opts.TierModels["claude"]["deep"] != "opus" {
		t.Errorf("tier_models.claude.deep = %q", opts.TierModels["claude"]["deep"])
	}
	deep := opts.TierChoices["claude"]["deep"]
	if deep.Default != "opus" || !slices.Equal(deep.Models, []string{"opus", "sonnet", "fable"}) {
		t.Errorf("tier_choices.claude.deep = %+v", deep)
	}
	if opts.DispatchModelsError != "" {
		t.Errorf("dispatch_models_error = %q, want empty", opts.DispatchModelsError)
	}
}

func TestHandleDispatchOptionsTierChoicesJSONShape(t *testing.T) {
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	set, err := parseDispatchModels(readDispatchFixture(t, "models_trial.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.dispatchModels = fakeModels(set, nil, nil)

	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	var raw struct {
		TierChoices map[string]map[string]map[string]json.RawMessage `json:"tier_choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.TierChoices["pi"]["standard"]["default"]; ok {
		t.Error("default present for a tier without one, want it omitted")
	}
	if got := string(raw.TierChoices["pi"]["standard"]["trial"]); got != `"openrouter/m/trial-1"` {
		t.Errorf("trial = %s", got)
	}
	if _, ok := raw.TierChoices["claude"]["deep"]["trial"]; ok {
		t.Error("trial present for a tier without one, want it omitted")
	}
}

func TestHandleDispatchOptionsModelsError(t *testing.T) {
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	s.dispatchModels = fakeModels(dispatchModelSet{}, errors.New("dispatch --models --json: exit status 2"), nil)
	s.dispatchEngines = func(context.Context, string) ([]string, error) { return []string{"pi", "claude"}, nil }

	req := httptest.NewRequest("GET", "http://"+dispatchHost+"/api/dispatch/options", nil)
	req.Host = dispatchHost
	req.AddCookie(&http.Cookie{Name: authCookie, Value: dispatchToken})
	rec := doDispatch(t, s, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"engines", "tier_models", "tier_choices"} {
		if got := string(raw[k]); got != "{}" {
			t.Errorf("%s = %s, want {}", k, got)
		}
	}
	if got := string(raw["engine_order"]); got != "[]" {
		t.Errorf("engine_order = %s, want []", got)
	}
	var errText string
	if err := json.Unmarshal(raw["dispatch_models_error"], &errText); err != nil || !strings.Contains(errText, "exit status 2") {
		t.Errorf("dispatch_models_error = %s, want the failure", raw["dispatch_models_error"])
	}
	var engines []string
	if err := json.Unmarshal(raw["dispatcher_engines"], &engines); err != nil || !slices.Equal(engines, []string{"pi", "claude"}) {
		t.Errorf("dispatcher_engines = %s, want the --engines order", raw["dispatcher_engines"])
	}
}

func TestHandleDispatchValidatesAgainstDispatchModels(t *testing.T) {
	set, err := parseDispatchModels(readDispatchFixture(t, "models_trial.json"))
	if err != nil {
		t.Fatal(err)
	}
	repo := newDispatchTestRepo(t, "1700000000-123")
	for _, tc := range []struct {
		name, engine, tier, model string
		want                      int
	}{
		{"listed literal", "claude", "deep", "fable", http.StatusOK},
		{"literal of another tier", "claude", "trivial", "fable", 400},
		{"cross-tier", "claude", "deep", "haiku", 400},
		{"glob entry", "claude", "trivial", "claude-haiku-*", 400},
		{"would match the glob", "claude", "trivial", "claude-haiku-4", 400},
		{"trial model", "pi", "standard", "openrouter/m/trial-1", http.StatusOK},
		{"glob default", "pi", "standard", "openrouter/m/*", 400},
		{"bracket", "pi", "standard", "x[y]", 400},
		{"leading dash", "pi", "standard", "-bad", 400},
		{"regex entry", "claude", "deep", "^claude-.*$", 400},
		{"unknown engine", "codex", "deep", "gpt-x", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: w\nbranch: b\n"}}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			s.dispatchModels = fakeModels(set, nil, nil)
			s.dispatchEngines = func(context.Context, string) ([]string, error) { return []string{"claude", "pi"}, nil }
			req := validDispatchRequest(repo, "new")
			req.Engine, req.Tier, req.Model = tc.engine, tc.tier, tc.model
			rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want != http.StatusOK && stub.count() != 0 {
				t.Errorf("runner called %d times for a refused model", stub.count())
			}
		})
	}
}

func TestHandleDispatchModelsErrorIs502(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: w\nbranch: b\n"}}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	s.dispatchModels = fakeModels(dispatchModelSet{}, errors.New("boom"), nil)
	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, "new"))))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "could not read dispatcher models: boom") {
		t.Errorf("body %s", rec.Body.String())
	}
	if n := stub.count(); n != 0 {
		t.Errorf("runner called %d times, want 0", n)
	}
}

func TestDispatchRejectsUndispatchableEngine(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	req := validDispatchRequest(repo, repo.Crews[0])
	req.Engine, req.Model = "codex", "gpt-5.6-sol"

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	if n := stub.count(); n != 0 {
		t.Errorf("runner called %d times, want 0", n)
	}
}

// attachRunner records, from inside the runner, that every --attach file
// exists with the right mode and bytes, since the handler removes them after.
type attachRunner struct {
	t      *testing.T
	result dispatchResult
	argv   []string
	dirs   []string
	paths  []string
	want   [][]byte
}

func (a *attachRunner) run(_ context.Context, x dispatchExec) dispatchResult {
	a.argv = x.Argv
	for i, arg := range x.Argv {
		if arg != "--attach" {
			continue
		}
		p := x.Argv[i+1]
		a.paths = append(a.paths, p)
		a.dirs = append(a.dirs, filepath.Dir(p))
		info, err := os.Stat(p)
		if err != nil {
			a.t.Errorf("attached file missing in runner: %v", err)
			continue
		}
		if info.Mode().Perm() != 0o600 {
			a.t.Errorf("mode %v, want 0600", info.Mode().Perm())
		}
		got, _ := os.ReadFile(p)
		if n := len(a.paths) - 1; n < len(a.want) && !bytes.Equal(got, a.want[n]) {
			a.t.Errorf("file %d bytes differ", n)
		}
	}
	return a.result
}

func dispatchWithImages(t *testing.T, repo dispatchRepo, imgs ...imageUpload) string {
	req := validDispatchRequest(repo, repo.Crews[0])
	req.Images = imgs
	return dispatchRequestJSON(t, req)
}

func TestDispatchAttachesImages(t *testing.T) {
	cases := []struct {
		name   string
		result dispatchResult
		want   int
	}{
		{"ok", dispatchResult{Stdout: "worker_id: worker:feat#1\n"}, http.StatusOK},
		{"exit 1", dispatchResult{ExitCode: 1, Stderr: "no"}, http.StatusUnprocessableEntity},
		{"run error", dispatchResult{Err: errors.New("boom")}, http.StatusBadGateway},
		{"timeout", dispatchResult{Err: context.DeadlineExceeded}, http.StatusGatewayTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			repo := newDispatchTestRepo(t, "1700000000-123")
			ar := &attachRunner{t: t, result: tc.result, want: [][]byte{pngBytes, jpgBytes}}
			s := newDispatchServer(t, ar.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			body := dispatchWithImages(t, repo, upload("a.png", pngBytes), upload("b.jpg", jpgBytes))
			rec := doDispatch(t, s, dispatchHTTPRequest("POST", body))
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if len(ar.paths) != 2 {
				t.Fatalf("got %d attach paths in %v, want 2", len(ar.paths), ar.argv)
			}
			title := slices.Index(ar.argv, "add widget")
			crewID := slices.Index(ar.argv, "--crew-id")
			for i, arg := range ar.argv {
				if arg != "--attach" {
					continue
				}
				if i < crewID+2 || i+1 >= title {
					t.Errorf("--attach at %d outside (--crew-id value, title) in %v", i, ar.argv)
				}
				p := ar.argv[i+1]
				if !filepath.IsAbs(p) || filepath.Dir(filepath.Dir(p)) != tmp ||
					!strings.HasPrefix(filepath.Base(filepath.Dir(p)), "houston-attach-") {
					t.Errorf("path %q not under a houston-attach-* dir in %s", p, tmp)
				}
			}
			for _, p := range append(ar.paths, ar.dirs[0]) {
				if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s still exists after the handler: %v", p, err)
				}
			}
		})
	}
}

func TestDispatchImageRefusalsLeaveNothing(t *testing.T) {
	big := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 11<<20)...)
	eleven := make([]imageUpload, 11)
	for i := range eleven {
		eleven[i] = upload("a.png", pngBytes)
	}
	cases := []struct {
		name string
		imgs []imageUpload
		body func(t *testing.T, repo dispatchRepo) string
		want int
	}{
		{"eleven images", eleven, nil, http.StatusBadRequest},
		{"not an image", []imageUpload{upload("a.png", []byte("just text"))}, nil, http.StatusBadRequest},
		{"11 MiB image", []imageUpload{upload("a.png", big)}, nil, http.StatusRequestEntityTooLarge},
		{"body over the cap", nil, func(t *testing.T, repo dispatchRepo) string {
			req := validDispatchRequest(repo, repo.Crews[0])
			req.Title = strings.Repeat("a", maxDispatchUploadBody)
			return dispatchRequestJSON(t, req)
		}, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			repo := newDispatchTestRepo(t, "1700000000-123")
			stub := &stubDispatchRunner{}
			s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
			var body string
			if tc.body != nil {
				body = tc.body(t, repo)
			} else {
				body = dispatchWithImages(t, repo, tc.imgs...)
			}
			rec := doDispatch(t, s, dispatchHTTPRequest("POST", body))
			if rec.Code != tc.want {
				t.Errorf("status %d, want %d", rec.Code, tc.want)
			}
			if n := stub.count(); n != 0 {
				t.Errorf("runner called %d times, want 0", n)
			}
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Errorf("temp dir has %d leftovers", len(left))
			}
		})
	}
}

func TestDispatchAttachProbe(t *testing.T) {
	t.Run("unsupported with images", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		repo := newDispatchTestRepo(t, "1700000000-123")
		stub := &stubDispatchRunner{}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		probes := 0
		s.dispatchAttach = func(context.Context, string) (bool, error) { probes++; return false, nil }
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchWithImages(t, repo, upload("a.png", pngBytes))))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status %d, want 422", rec.Code)
		}
		if got, want := decodeDispatchResponse(t, rec).Error, "this host's dispatch can't attach images \u2014 update dispatch, or remove the images"; got != want {
			t.Errorf("error %q, want %q", got, want)
		}
		if stub.count() != 0 || probes != 1 {
			t.Errorf("runner %d, probes %d; want 0, 1", stub.count(), probes)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("temp dir has %d leftovers", len(left))
		}
	})
	t.Run("unsupported without images", func(t *testing.T) {
		repo := newDispatchTestRepo(t, "1700000000-123")
		stub := &stubDispatchRunner{result: dispatchResult{Stdout: "worker_id: worker:feat#1\n"}}
		s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
		probes := 0
		s.dispatchAttach = func(context.Context, string) (bool, error) { probes++; return false, nil }
		rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, repo.Crews[0]))))
		if rec.Code != http.StatusOK || probes != 0 {
			t.Errorf("status %d, probes %d; want 200, 0", rec.Code, probes)
		}
	})
}

func TestHandleDispatchOptionsAttachProbeError(t *testing.T) {
	s := newDispatchServer(t, nil, stubDispatchRepos(nil, nil))
	s.dispatchAttach = func(context.Context, string) (bool, error) {
		return true, errors.New("dispatch --help: timed out")
	}
	opts := getDispatchOptions(t, s)
	if opts.DispatchAttach {
		t.Error("dispatch_attach = true on a probe error")
	}
	if !strings.Contains(opts.DispatchAttachError, "timed out") {
		t.Errorf("dispatch_attach_error = %q, want the failure", opts.DispatchAttachError)
	}
}

func TestDispatchAttachProbeError(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	s.dispatchAttach = func(context.Context, string) (bool, error) { return false, errors.New("exec failed") }
	req := validDispatchRequest(repo, dispatchNewCrew)
	req.Images = []imageUpload{upload("a.png", pngBytes)}
	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502: %s", rec.Code, rec.Body)
	}
	if got, want := decodeDispatchResponse(t, rec).Error, "could not check dispatch's --attach support: exec failed"; got != want {
		t.Errorf("error %q, want %q", got, want)
	}
	if stub.count() != 0 {
		t.Errorf("runner ran %d times", stub.count())
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("temp dir has %d leftovers", len(left))
	}
	if crewOf(t, s).has(dispatchTestNewCrewID) {
		t.Error("crew minted before the attach check")
	}
}

func TestDispatchImageWriteFailure(t *testing.T) {
	tmp := t.TempDir()
	notDir := filepath.Join(tmp, "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	repo := newDispatchTestRepo(t, "1700000000-123")
	t.Setenv("TMPDIR", notDir)
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	req := validDispatchRequest(repo, dispatchNewCrew)
	req.Images = []imageUpload{upload("a.png", pngBytes)}
	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, req)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: %s", rec.Code, rec.Body)
	}
	if got := decodeDispatchResponse(t, rec).Error; got != "could not save images" {
		t.Errorf("error %q", got)
	}
	if stub.count() != 0 {
		t.Errorf("runner ran %d times", stub.count())
	}
	// houston never deletes a crew crew init made, and the response names it.
	if !crewOf(t, s).has(dispatchTestNewCrewID) {
		t.Error("minted crew vanished")
	}
}

// A crew that cannot answer is not a crew that lists no such id: the check
// answers 502, never a 404 that blames the request.
func TestDispatchExistingCrewWhenCrewIsUnavailable(t *testing.T) {
	repo := newDispatchTestRepo(t, "1700000000-123")
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	crewOf(t, s).listErr = errors.New("exit 1: secret path /state/crews")

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, "1700000000-123"))))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502: %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, "secret") {
		t.Errorf("crew's own words reached the response: %s", body)
	}
	if stub.count() != 0 {
		t.Errorf("runner ran %d times", stub.count())
	}
}

// `crew init` failing is a 500 whose body carries none of crew's words.
func TestDispatchNewCrewInitFailure(t *testing.T) {
	repo := newDispatchTestRepo(t)
	stub := &stubDispatchRunner{}
	s := newDispatchServer(t, stub.run, stubDispatchRepos([]dispatchRepo{repo}, nil))
	crewOf(t, s).initErr = errors.New("crew init: exit 1: /state/crews: permission denied")

	rec := doDispatch(t, s, dispatchHTTPRequest("POST", dispatchRequestJSON(t, validDispatchRequest(repo, dispatchNewCrew))))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, "/state") || strings.Contains(body, "permission") {
		t.Errorf("crew's own words reached the response: %s", body)
	}
	if stub.count() != 0 {
		t.Errorf("runner ran %d times", stub.count())
	}
}
