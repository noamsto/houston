package server

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/noamsto/houston/crewview"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxDispatchBody       = 256 << 10
	maxDispatchSpec       = 64 << 10
	dispatchTitleMaxRunes = 200
	dispatchTimeout       = 120 * time.Second

	// dispatchNewCrew is the sentinel that tells handleDispatch to mint a
	// crew id itself rather than requiring one of dispatchCrewRe's shape.
	dispatchNewCrew = "new"
)

// dispatchTiers, dispatchEfforts and dispatchPlans are closed enums dispatch
// itself enforces; validateDispatch rejects anything else before it ever
// reaches argv.
var (
	dispatchTiers   = []string{"trivial", "standard", "deep"}
	dispatchEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	dispatchPlans   = []string{"required", "provided"}
)

var (
	dispatchCrewRe  = regexp.MustCompile(`^[0-9]{1,20}-[0-9]{1,10}$`)
	dispatchIssueRe = regexp.MustCompile(`^([0-9]{1,9}|[A-Z]{2,10}-[0-9]{1,9})$`)
	// dispatchIssueShapedTitleRe matches what dispatch's own leading-options
	// loop would consume as an issue rather than a title.
	dispatchIssueShapedTitleRe = regexp.MustCompile(`^(#?[0-9]+|[A-Z]{2,}-[0-9]+)$`)
	dispatchWorkerIDRe         = regexp.MustCompile(`^worker_id:\s*(\S+)\s*$`)
	dispatchIssueURLRe         = regexp.MustCompile(`https://github\.com/\S+/issues/[0-9]+`)
)

// dispatchRequest is the POST /api/dispatch body.
type dispatchRequest struct {
	Repo   string `json:"repo"`
	Title  string `json:"title"`
	Spec   string `json:"spec"`
	Tier   string `json:"tier"`
	Engine string `json:"engine"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Plan   string `json:"plan"`
	Crew   string `json:"crew"`
	Issue  string `json:"issue"`

	Images []imageUpload `json:"images"`
}

// dispatchRepo is one repo houston knows about, offered by the options
// endpoint and matched against on submit.
type dispatchRepo struct {
	Path  string   `json:"path"`
	Name  string   `json:"name"`
	Crews []string `json:"crews"` // newest first, never nil

	// Home is the subset of Crews homed in this repo (`crew crews --home`),
	// not ones that merely dispatched workers into it from another repo.
	Home []string `json:"home"`

	// Registered is true when the repo is in houston's persisted registry
	// (it may also have a tmux window).
	Registered bool `json:"registered"`

	// commonDir is <repo>/.git (or a linked worktree's shared common dir).
	// Not exposed to the client.
	commonDir string
}

// dispatchOptions is the GET /api/dispatch/options body — the form's source
// of truth so the UI never hardcodes an allowlist the server could disagree
// with.
type dispatchOptions struct {
	Repos       []dispatchRepo               `json:"repos"`
	Tiers       []string                     `json:"tiers"`
	Efforts     []string                     `json:"efforts"`
	Plans       []string                     `json:"plans"`
	Engines     map[string][]string          `json:"engines"`
	EngineOrder []string                     `json:"engine_order"`
	TierModels  map[string]map[string]string `json:"tier_models"`
	// TierChoices is the per-tier model list the form offers; Engines is the
	// per-engine union for callers with no tier.
	TierChoices map[string]map[string]dispatchTierModels `json:"tier_choices"`

	RepoRoots []string `json:"repo_roots"`
	// DispatcherEngines is every engine `dispatch --engines` reports (what
	// validateDispatcher accepts): the tier map's engines first, in its
	// order, then the rest in their own order.
	DispatcherEngines      []string `json:"dispatcher_engines"`
	DispatcherEnginesError string   `json:"dispatcher_engines_error,omitempty"`
	// DispatchModelsError is why the models above are empty: dispatch's tier
	// map could not be read.
	DispatchModelsError string `json:"dispatch_models_error,omitempty"`
	// DispatchAttachError is why DispatchAttach is false because the probe
	// itself failed, as opposed to dispatch lacking the flag.
	DispatchAttachError string `json:"dispatch_attach_error,omitempty"`
	// DispatchAttach is whether this host's dispatch has --attach.
	// DispatcherAttach is constant true: a peer houston that omits it is too
	// old to accept images.
	DispatchAttach   bool `json:"dispatch_attach"`
	DispatcherAttach bool `json:"dispatcher_attach"`
}

// dispatchResponse covers every documented response shape: an error alone, a
// success (worker_id/branch/issue_url/output), or a 422/502/504 that carries
// output or a partial worker_id alongside the error.
type dispatchResponse struct {
	Error    string `json:"error,omitempty"`
	WorkerID string `json:"worker_id,omitempty"`
	Branch   string `json:"branch,omitempty"`
	IssueURL string `json:"issue_url,omitempty"`
	Output   string `json:"output,omitempty"`
	Crew     string `json:"crew,omitempty"`
}

// dispatchError is a validation failure. msg names the field and the reason
// because the UI shows it verbatim; field lets the log name what failed
// without repeating the rejected value.
type dispatchError struct {
	field string
	code  int
	msg   string
}

func (e *dispatchError) Error() string { return e.msg }

// validateDispatch trims the title, defaults plan, and checks every field
// against a closed enum or an anchored regex. Repo and crew membership are
// checked by the handler.
func validateDispatch(req dispatchRequest, models dispatchModelSet) (dispatchRequest, *dispatchError) {
	out := req
	out.Title = strings.TrimSpace(req.Title)
	if out.Plan == "" {
		out.Plan = "required"
	}

	if !slices.Contains(dispatchTiers, out.Tier) {
		return out, &dispatchError{"tier", http.StatusBadRequest, "tier must be one of " + strings.Join(dispatchTiers, ", ")}
	}
	if !slices.Contains(dispatchEfforts, out.Effort) {
		return out, &dispatchError{"effort", http.StatusBadRequest, "effort must be one of " + strings.Join(dispatchEfforts, ", ")}
	}
	if !slices.Contains(dispatchPlans, out.Plan) {
		return out, &dispatchError{"plan", http.StatusBadRequest, "plan must be one of " + strings.Join(dispatchPlans, ", ")}
	}
	if _, ok := models.Engines[out.Engine]; !ok {
		return out, &dispatchError{"engine", http.StatusBadRequest, "engine must be one of " + strings.Join(models.EngineOrder, ", ")}
	}
	if !slices.Contains(models.Tiers[out.Engine][out.Tier].Models, out.Model) {
		return out, &dispatchError{"model", http.StatusBadRequest, "model is not valid for engine " + out.Engine}
	}

	switch {
	case out.Title == "":
		return out, &dispatchError{"title", http.StatusBadRequest, "title must not be empty"}
	case utf8.RuneCountInString(out.Title) > dispatchTitleMaxRunes:
		return out, &dispatchError{"title", http.StatusBadRequest, "title must be at most " + strconv.Itoa(dispatchTitleMaxRunes) + " characters"}
	case strings.HasPrefix(out.Title, "-"):
		return out, &dispatchError{"title", http.StatusBadRequest, "title must not start with -"}
	case out.Title == "resume":
		return out, &dispatchError{"title", http.StatusBadRequest, `title must not equal "resume"`}
	case dispatchIssueShapedTitleRe.MatchString(out.Title):
		return out, &dispatchError{"title", http.StatusBadRequest, "title must not look like a GitHub issue or Linear id"}
	case dispatchHasControlRune(out.Title):
		return out, &dispatchError{"title", http.StatusBadRequest, "title must not contain control or formatting characters"}
	case !dispatchHasASCIIAlnum(out.Title):
		return out, &dispatchError{"title", http.StatusBadRequest, "title needs at least one Latin letter or digit for the branch name"}
	}

	if out.Issue != "" && !dispatchIssueRe.MatchString(out.Issue) {
		return out, &dispatchError{"issue", http.StatusBadRequest, "issue must be a GitHub issue number or a Linear id"}
	}
	// Required, not optional: the fallback would be houston's own inherited
	// $CREW_ID — whichever crew launched houston, possibly another repo's.
	if out.Crew != dispatchNewCrew && !dispatchCrewRe.MatchString(out.Crew) {
		return out, &dispatchError{"crew", http.StatusBadRequest, `crew is required and must be "new" or look like <unix>-<pid>`}
	}

	return out, nil
}

func dispatchHasControlRune(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Cc, unicode.Cf) {
			return true
		}
	}
	return false
}

func dispatchHasASCIIAlnum(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return true
		}
	}
	return false
}

// listDispatchRepos computes the known-repo set fresh per request: every
// distinct tmux @git_root (the same snapshot /api/workspace rolls up) plus the
// registry's paths. A tmux root is resolved to its git common dir so a repo's
// worktrees collapse to one entry, and symlink-resolved so a window opened
// through a symlink dedupes against the registry's resolved entry. Registry
// paths are already resolved main checkouts, so they skip the git lookup.
func listDispatchRepos(lister workspaceLister, commonDir func(root string) (string, error), registryPaths []string, crewsOf func(repoPath string) (crews, home []string)) ([]dispatchRepo, error) {
	wins, err := lister.ListWindowOptions()
	if err != nil {
		return nil, err
	}

	seenRoots := make(map[string]bool)
	byPath := make(map[string]string) // repo path -> common dir
	for _, win := range wins {
		root := win.GitRoot
		if root == "" || seenRoots[root] {
			continue
		}
		seenRoots[root] = true

		if repo, ok := dispatchRepoPath(commonDir, root); ok {
			byPath[repo] = filepath.Join(repo, ".git")
		}
	}
	for _, repo := range registryPaths {
		byPath[repo] = filepath.Join(repo, ".git")
	}

	repos := make([]dispatchRepo, 0, len(byPath))
	for repo, dir := range byPath {
		crews, home := []string{}, []string{}
		if crewsOf != nil {
			crews, home = crewsOf(repo)
		}
		repos = append(repos, dispatchRepo{
			Path:       repo,
			Name:       filepath.Base(repo),
			Crews:      crews,
			Home:       home,
			Registered: slices.Contains(registryPaths, repo),
			commonDir:  dir,
		})
	}
	sort.Slice(repos, func(i, j int) bool {
		if repos[i].Name != repos[j].Name {
			return repos[i].Name < repos[j].Name
		}
		return repos[i].Path < repos[j].Path
	})
	return repos, nil
}

// dispatchRepoPath resolves a tmux @git_root to the symlink-resolved main
// checkout that owns it.
func dispatchRepoPath(commonDir func(root string) (string, error), root string) (string, bool) {
	dir, err := commonDir(root)
	if err != nil {
		return "", false
	}
	if filepath.Base(dir) != ".git" {
		// Bare repos and anything else without a normal "<repo>/.git"
		// layout have no directory dispatch could run against.
		return "", false
	}
	repo, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return "", false
	}
	return repo, true
}

// dispatchCrewsTimeout bounds the `crew crews` calls one options request makes.
const dispatchCrewsTimeout = 10 * time.Second

// repoCrews lists repoPath's crews through `crew crews`, newest first by the
// numeric prefix of the <unix>-<pid> id, and the subset homed in the repo
// (`--home`). No crew, or a crew that cannot answer, is no crews: the form
// still lists the repo.
func (s *Server) repoCrews(repoPath string) (crews, home []string) {
	crews, home = []string{}, []string{}
	if s.crewCLI == nil {
		return crews, home
	}
	ctx, cancel := context.WithTimeout(context.Background(), dispatchCrewsTimeout)
	defer cancel()
	all, err := crewview.ListCrews(ctx, s.crewCLI, repoPath, false)
	if err != nil {
		slog.Warn("dispatch: crew crews failed", "repo", repoPath, "err", err)
		return crews, home
	}
	homed, err := crewview.ListCrews(ctx, s.crewCLI, repoPath, true)
	if err != nil {
		slog.Warn("dispatch: crew crews --home failed", "repo", repoPath, "err", err)
	}
	homeSet := map[string]bool{}
	for _, r := range homed {
		homeSet[r.ID] = true
	}
	for _, r := range all {
		if dispatchCrewRe.MatchString(r.ID) {
			crews = append(crews, r.ID)
		}
	}
	sort.Slice(crews, func(i, j int) bool {
		ni, nj := dispatchCrewUnixPrefix(crews[i]), dispatchCrewUnixPrefix(crews[j])
		if ni != nj {
			return ni > nj
		}
		return crews[i] > crews[j]
	})
	for _, id := range crews {
		if homeSet[id] {
			home = append(home, id)
		}
	}
	return crews, home
}

// errCrewUnavailable is a crew that could not answer: not a crew that lists
// no such id.
var errCrewUnavailable = errors.New("crew is unavailable")

// crewRow is crew's row for crewID among repoPath's crews. found is false when
// crew answered and lists no such crew; err is set when it could not answer.
func (s *Server) crewRow(ctx context.Context, repoPath, crewID string) (row crewview.CrewRow, found bool, err error) {
	if s.crewCLI == nil {
		return crewview.CrewRow{}, false, errCrewUnavailable
	}
	rows, err := crewview.ListCrews(ctx, s.crewCLI, repoPath, false)
	if err != nil {
		slog.Warn("dispatch: crew crews failed", "repo", repoPath, "err", err)
		return crewview.CrewRow{}, false, errCrewUnavailable
	}
	for _, r := range rows {
		if r.ID == crewID {
			return r, true, nil
		}
	}
	return crewview.CrewRow{}, false, nil
}

func dispatchCrewUnixPrefix(id string) int64 {
	before, _, ok := strings.Cut(id, "-")
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(before, 10, 64)
	return n
}

// handleDispatchOptions serves the form's source of truth.
//
//	GET /api/dispatch/options → dispatchOptions
func (s *Server) handleDispatchOptions(w http.ResponseWriter, r *http.Request) {
	repos, err := s.dispatchRepos()
	if err != nil {
		slog.Error("dispatch options: list repos failed", "error", err)
		writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not list repos: " + err.Error()})
		return
	}

	serverPath := s.dispatchServerPath(r.Context(), "dispatch options")
	models, modelsErr := s.dispatchModelSet(r.Context(), serverPath)
	modelsErrText := ""
	if modelsErr != nil {
		slog.Warn("dispatch options: model lookup failed", "error", modelsErr)
		modelsErrText = modelsErr.Error()
	}

	attach, attachErr := s.dispatchAttach(r.Context(), serverPath)
	attachErrText := ""
	if attachErr != nil {
		slog.Warn("dispatch options: attach probe failed", "error", attachErr)
		attachErrText = attachErr.Error()
		attach = false
	}

	engines := []string{}
	enginesErr := ""
	listed, err := s.dispatchEngines(r.Context(), serverPath)
	switch {
	case err != nil:
		slog.Warn("dispatch options: engine lookup failed", "error", err)
		enginesErr = err.Error()
	default:
		for _, e := range models.EngineOrder {
			if slices.Contains(listed, e) {
				engines = append(engines, e)
			}
		}
		for _, e := range listed {
			if !slices.Contains(engines, e) {
				engines = append(engines, e)
			}
		}
	}

	if modelsErr != nil {
		models = dispatchModelSet{
			EngineOrder: []string{},
			Engines:     map[string][]string{},
			TierModels:  map[string]map[string]string{},
			Tiers:       map[string]map[string]dispatchTierModels{},
		}
	}

	writeDispatchJSON(w, http.StatusOK, dispatchOptions{
		Repos:                  repos,
		Tiers:                  dispatchTiers,
		Efforts:                dispatchEfforts,
		Plans:                  dispatchPlans,
		Engines:                models.Engines,
		EngineOrder:            models.EngineOrder,
		TierModels:             models.TierModels,
		TierChoices:            models.Tiers,
		RepoRoots:              s.repoReg.Roots(),
		DispatcherEngines:      engines,
		DispatcherEnginesError: enginesErr,
		DispatchModelsError:    modelsErrText,
		DispatchAttach:         attach,
		DispatchAttachError:    attachErrText,
		DispatcherAttach:       true,
	})
}

// handleDispatch launches a worker through the host's dispatch CLI.
//
//	POST /api/dispatch {"repo","title","spec","tier","engine","model","effort","plan","crew","issue"}
//
// Every value that reaches argv is either a server constant or matched a
// closed enum / anchored regex in validateDispatch; the only free text
// (title) is a single argv element that cannot start with "-" and cannot
// equal "resume".
func (s *Server) handleDispatch(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	dlog := &dispatchLog{}
	defer dlog.emit(start)

	r.Body = http.MaxBytesReader(w, r.Body, maxDispatchUploadBody)
	var req dispatchRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		code, msg := http.StatusBadRequest, "malformed request body"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			code, msg = http.StatusRequestEntityTooLarge, "request body too large"
		}
		dlog.status = code
		writeDispatchJSON(w, code, dispatchResponse{Error: msg})
		return
	}
	dlog.specBytes = len(req.Spec)

	if len(req.Spec) > maxDispatchSpec {
		dlog.status = http.StatusRequestEntityTooLarge
		writeDispatchJSON(w, http.StatusRequestEntityTooLarge, dispatchResponse{Error: "spec too large"})
		return
	}

	imgs, ierr := validateImages(req.Images)
	if ierr != nil {
		dlog.field = ierr.field
		dlog.status = ierr.code
		writeDispatchJSON(w, ierr.code, dispatchResponse{Error: ierr.msg})
		return
	}
	dlog.images = len(imgs)
	for _, img := range imgs {
		dlog.imageBytes += len(img.data)
	}

	serverPath := s.dispatchServerPath(r.Context(), "dispatch")
	models, modelsErr := s.dispatchModelSet(r.Context(), serverPath)
	if modelsErr != nil {
		slog.Warn("dispatch: model lookup failed", "error", modelsErr)
		dlog.status = http.StatusBadGateway
		writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not read dispatcher models: " + modelsErr.Error()})
		return
	}
	valid, derr := validateDispatch(req, models)
	if derr != nil {
		dlog.field = derr.field
		dlog.status = derr.code
		writeDispatchJSON(w, derr.code, dispatchResponse{Error: derr.msg})
		return
	}

	// A failed engine lookup leaves the allowlist validateDispatch already
	// applied.
	if listed, err := s.dispatchEngines(r.Context(), serverPath); err == nil && !slices.Contains(listed, valid.Engine) {
		dlog.field = "engine"
		dlog.status = http.StatusBadRequest
		writeDispatchJSON(w, http.StatusBadRequest, dispatchResponse{Error: "engine is not available on this host"})
		return
	}

	repos, err := s.dispatchRepos()
	if err != nil {
		dlog.status = http.StatusBadGateway
		writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not list repos: " + err.Error()})
		return
	}

	repoPath := filepath.Clean(valid.Repo)
	var repo dispatchRepo
	found := false
	for _, cand := range repos {
		if cand.Path == repoPath {
			repo, found = cand, true
			break
		}
	}
	if !found {
		dlog.status = http.StatusNotFound
		writeDispatchJSON(w, http.StatusNotFound, dispatchResponse{Error: "repo is not a known repo"})
		return
	}

	// Everything below is validated (bounded, enum, or anchored-regex) and
	// repo is now a known path, so it's safe to log in full.
	dlog.setValidated(valid, repo.Path)

	if valid.Crew != dispatchNewCrew {
		_, ok, err := s.crewRow(r.Context(), repo.Path, valid.Crew)
		switch {
		case err != nil:
			dlog.status = http.StatusBadGateway
			writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not list the repo's crews"})
			return
		case !ok:
			dlog.status = http.StatusNotFound
			writeDispatchJSON(w, http.StatusNotFound, dispatchResponse{Error: "crew is not a crew of this repo"})
			return
		}
	}

	if len(imgs) > 0 {
		supported, perr := s.dispatchAttach(r.Context(), serverPath)
		if perr != nil {
			slog.Warn("dispatch: attach probe failed", "error", perr)
			dlog.status = http.StatusBadGateway
			writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not check dispatch's --attach support: " + perr.Error()})
			return
		}
		if !supported {
			dlog.status = http.StatusUnprocessableEntity
			writeDispatchJSON(w, http.StatusUnprocessableEntity, dispatchResponse{Error: "this host's dispatch can't attach images — update dispatch, or remove the images"})
			return
		}
	}

	select {
	case s.dispatchSlot <- struct{}{}:
		defer func() { <-s.dispatchSlot }()
	default:
		dlog.status = http.StatusTooManyRequests
		writeDispatchJSON(w, http.StatusTooManyRequests, dispatchResponse{Error: "another dispatch is already running"})
		return
	}

	if valid.Crew == dispatchNewCrew {
		id, merr := s.mintDispatchCrew(r.Context(), repo.Path)
		if merr != nil {
			dlog.status = merr.code
			writeDispatchJSON(w, merr.code, dispatchResponse{Error: merr.msg})
			return
		}
		valid.Crew = id
		dlog.crew = id
	}

	var attachPaths []string
	if len(imgs) > 0 {
		dir, err := os.MkdirTemp("", "houston-attach-*")
		if err == nil {
			defer os.RemoveAll(dir)
			attachPaths, err = writeImages(dir, imgs)
		}
		if err != nil {
			slog.Warn("dispatch: could not save images", "error", err)
			dlog.status = http.StatusInternalServerError
			writeDispatchJSON(w, http.StatusInternalServerError, dispatchResponse{Error: "could not save images", Crew: valid.Crew})
			return
		}
	}

	// Detached from the request: a phone dropping its connection mid-dispatch
	// must not kill dispatch half-way through scaffolding a worktree/issue.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.dispatchTimeout)
	defer cancel()

	argv := []string{"dispatch", valid.Tier, valid.Model, "--effort", valid.Effort, "--agent", valid.Engine, "--plan", valid.Plan, "--crew-id", valid.Crew}
	for _, p := range attachPaths {
		argv = append(argv, "--attach", p)
	}
	if valid.Issue != "" {
		argv = append(argv, valid.Issue)
	}
	argv = append(argv, valid.Title)

	res := s.dispatchRunner(ctx, dispatchExec{Dir: repo.Path, Argv: argv, Spec: valid.Spec, ServerPath: serverPath})
	dlog.exitCode = res.ExitCode

	switch {
	case errors.Is(res.Err, context.DeadlineExceeded):
		body := dispatchResponse{
			Error: "dispatch timed out — the worker window may exist without an agent or stall-watch and may need `dispatch resume` from that worktree",
			Crew:  valid.Crew,
		}
		if id := dispatchWorkerID(res.Stdout); id != "" {
			body.WorkerID = id
			dlog.workerID = id
		}
		dlog.status = http.StatusGatewayTimeout
		writeDispatchJSON(w, http.StatusGatewayTimeout, body)
	case res.Err != nil:
		dlog.status = http.StatusBadGateway
		writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "could not run dispatch: " + res.Err.Error(), Crew: valid.Crew})
	case res.ExitCode != 0:
		// The crew stays (crew init made it and houston does not remove a
		// crew), so it is reported for a retry.
		crew := valid.Crew
		errMsg := res.Stderr
		if errMsg == "" {
			errMsg = "dispatch failed"
		}
		dlog.status = http.StatusUnprocessableEntity
		writeDispatchJSON(w, http.StatusUnprocessableEntity, dispatchResponse{Error: errMsg, Output: res.Stdout, Crew: crew})
	default:
		id := dispatchWorkerID(res.Stdout)
		if id == "" {
			dlog.status = http.StatusBadGateway
			writeDispatchJSON(w, http.StatusBadGateway, dispatchResponse{Error: "dispatch exited 0 without printing a worker_id", Output: res.Stdout, Crew: valid.Crew})
			return
		}
		dlog.workerID = id
		dlog.status = http.StatusOK
		if _, err := s.repoReg.Add(repo.Path); err != nil {
			slog.Debug("dispatch: repo not remembered", "repo", repo.Path, "reason", err)
		}
		writeDispatchJSON(w, http.StatusOK, dispatchResponse{
			WorkerID: id,
			Branch:   dispatchBranch(id),
			IssueURL: dispatchIssueURL(res.Stdout, res.Stderr),
			Output:   res.Stdout,
			Crew:     valid.Crew,
		})
	}
}

// mintDispatchCrew has `crew new` mint a crew id (crew owns the format and its
// uniqueness) and creates it through `crew init`, both run in repoPath, so
// houston never makes a directory under the crew state itself.
func (s *Server) mintDispatchCrew(ctx context.Context, repoPath string) (string, *dispatchError) {
	if s.crewCLI == nil {
		return "", &dispatchError{"crew", http.StatusServiceUnavailable, "crew is not available"}
	}
	id, err := crewview.NewCrewID(ctx, s.crewCLI, repoPath)
	if err != nil {
		// crew's own words (paths, stderr) stay in the log, not the response.
		slog.Warn("dispatch: crew new failed", "err", err)
		return "", &dispatchError{"crew", http.StatusInternalServerError, "could not create crew"}
	}
	if _, err := crewview.InitCrew(ctx, s.crewCLI, repoPath, id); err != nil {
		slog.Warn("dispatch: crew init failed", "err", err)
		return "", &dispatchError{"crew", http.StatusInternalServerError, "could not create crew"}
	}
	return id, nil
}

// dispatchWorkerID returns the first stdout line matching `worker_id: …`,
// dispatch's own success marker.
func dispatchWorkerID(stdout string) string {
	for line := range strings.SplitSeq(stdout, "\n") {
		if m := dispatchWorkerIDRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

// dispatchBranch strips worker_id down to its branch: "worker:<branch>#<session>".
func dispatchBranch(workerID string) string {
	b := strings.TrimPrefix(workerID, "worker:")
	if i := strings.IndexByte(b, '#'); i >= 0 {
		b = b[:i]
	}
	return b
}

// dispatchIssueURL reports the first issue URL dispatch printed, if any — it
// mints one via `gh issue create` only when no issue was passed, and never
// prints one itself otherwise.
func dispatchIssueURL(stdout, stderr string) string {
	if m := dispatchIssueURLRe.FindString(stdout); m != "" {
		return m
	}
	return dispatchIssueURLRe.FindString(stderr)
}

func writeDispatchJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// dispatchLog accumulates one request's outcome for a single slog.Info call.
// Request fields are set only after validation and the repo match, so a
// rejected value never reaches the log.
type dispatchLog struct {
	validated bool
	field     string

	repo, tier, engine, model, effort, plan, crew, issue, title string
	specBytes, status, exitCode                                 int
	workerID                                                    string
	images, imageBytes                                          int
}

func (l *dispatchLog) setValidated(req dispatchRequest, repoPath string) {
	l.validated = true
	l.repo, l.tier, l.engine, l.model = repoPath, req.Tier, req.Engine, req.Model
	l.effort, l.plan, l.crew, l.issue, l.title = req.Effort, req.Plan, req.Crew, req.Issue, req.Title
}

func (l *dispatchLog) emit(start time.Time) {
	args := []any{"status", l.status, "spec_bytes", l.specBytes, "images", l.images, "image_bytes", l.imageBytes, "duration", time.Since(start)}
	switch {
	case l.validated:
		args = append(args,
			"repo", l.repo, "tier", l.tier, "engine", l.engine, "model", l.model,
			"effort", l.effort, "plan", l.plan, "crew", l.crew, "issue", l.issue,
			"title", l.title, "worker_id", l.workerID, "exit_code", l.exitCode,
		)
	case l.field != "":
		args = append(args, "field", l.field)
	}
	slog.Info("dispatch", args...)
}
