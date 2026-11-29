package runs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/noamsto/houston/hub"
)

// checkoutResolveBudget caps the uncached git resolutions one tick may run:
// each can take up to commonDirTimeout, so a hung git or a cold start with
// many sessions must not stall a crew tick for N times that.
const checkoutResolveBudget = 8

type checkoutEntry struct {
	commonDir, branch string
	ok                bool
	at                time.Time
}

// checkoutResolver maps a session's cwd to its git common dir and checked-out
// branch. A success is kept while the cwd stays in the hub's snapshot
// (beginTick drops the rest); a failure answers not-ok and is retried after
// projectRetryAfter. Only the crew source's goroutine uses it, so it has no
// mutex.
type checkoutResolver struct {
	cache map[string]checkoutEntry
	left  int // uncached resolutions this tick may still run

	run func(cwd string) (commonDir, branch string, err error)
	now func() time.Time
}

func newCheckoutResolver() *checkoutResolver {
	return &checkoutResolver{cache: map[string]checkoutEntry{}, run: gitCheckout, now: time.Now}
}

// beginTick starts a scan tick: entries for cwds absent from cwds are dropped,
// which bounds the cache by the hub's sessions, and the resolution budget is
// refilled.
func (c *checkoutResolver) beginTick(cwds map[string]bool) {
	maps.DeleteFunc(c.cache, func(cwd string, _ checkoutEntry) bool { return !cwds[cwd] })
	c.left = checkoutResolveBudget
}

// resolve answers cwd's absolute common dir and branch; branch is "" on a
// detached HEAD. Over this tick's budget it answers not-ok without recording
// a failure, so the cwd is tried on a later tick.
func (c *checkoutResolver) resolve(cwd string) (commonDir, branch string, ok bool) {
	if e, hit := c.cache[cwd]; hit && (e.ok || c.now().Sub(e.at) < projectRetryAfter) {
		return e.commonDir, e.branch, e.ok
	}
	if c.left <= 0 {
		return "", "", false
	}
	c.left--
	e := checkoutEntry{at: c.now()}
	if dir, br, err := c.run(cwd); err == nil {
		e.commonDir, e.branch, e.ok = dir, br, true
	}
	c.cache[cwd] = e
	return e.commonDir, e.branch, e.ok
}

// gitCheckout is checkoutResolver.run in production: one git exec answering
// both the common dir and the branch.
func gitCheckout(cwd string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commonDirTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir", "--abbrev-ref", "HEAD").Output() //nolint:gosec // fixed git argv; cwd is one argument (no shell), the hook-reported directory git is asked about
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return "", "", fmt.Errorf("git rev-parse: %d lines, want 2", len(lines))
	}
	branch := lines[1]
	if branch == "HEAD" {
		branch = ""
	}
	return lines[0], branch, nil
}

// pathExists is attributeSessions' exists in production: a path that is
// provably absent answers false; any other stat failure is an error, which
// proves nothing either way.
func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// attributeSessions files each hub session the hooks layer keys by its own id
// under the crew worker whose (bus, branch) it provably belongs to, so Fleet
// nests it in that crew's group. A session the hooks layer vouches for on its
// pane (paneSessions) is skipped: its pane already carries its identity. The
// first rule that answers wins:
//
//  1. its id is an engine session a dispatch/resume row recorded (that row's
//     crew);
//  2. its cwd exists and git resolves it to a resolved bus's common dir and a
//     branch whose identity names a crew (checkouts nil disables this);
//  3. its cwd is provably gone and its leaf and <org>/<repo> parent match
//     exactly one crew branch on one bus (the worktree-per-branch layout).
//
// The result is keyed sessionKeyFor(sid) and carries identity only, marked
// History, so it never lists a run alone.
func attributeSessions(snap []hub.SessionView, paneSessions map[string]string, idsByBus map[string]map[string]crewIdentity, homes map[string]string, checkouts *checkoutResolver, exists func(path string) (bool, error)) map[string]Run {
	buses := slices.Sorted(maps.Keys(idsByBus))
	byClean := make(map[string]string, len(buses))
	for _, bus := range buses {
		byClean[filepath.Clean(bus)] = bus
	}
	bySID := indexSessionIDs(buses, idsByBus)
	out := map[string]Run{}
	for _, v := range snap {
		if v.SessionID == "" || v.TmuxPane != "" && paneSessions[v.TmuxPane] == v.SessionID {
			continue
		}
		hit := bySID[v.SessionID]
		if hit.hits > 1 {
			continue
		}
		bus, branch, crewID := hit.bus, hit.branch, hit.crewID
		ok := hit.hits == 1 && crewID != ""
		if !ok && filepath.IsAbs(v.CWD) {
			present, err := exists(v.CWD)
			switch {
			case err != nil:
			case present && checkouts != nil:
				bus, branch, crewID, ok = byCheckout(v, checkouts, byClean, idsByBus)
			case !present:
				bus, branch, crewID, ok = byLayout(v.CWD, buses, idsByBus)
			}
		}
		if !ok {
			continue
		}
		crew := &CrewRef{Name: crewID, Home: homes[crewID], History: true}
		// Labels are the branch's newest dispatch: another crew's must not label this one.
		if id := idsByBus[bus][branch]; id.crew == crewID {
			crew.Codename, crew.Color, crew.Title, crew.Tier, crew.Model = id.codename, id.color, id.title, id.tier, id.model
		}
		out[sessionKeyFor(v.SessionID)] = Run{
			Role:    RoleWorker,
			Branch:  branch,
			Project: ProjectFromCommonDir(filepath.Dir(bus)),
			CrewBus: bus,
			Crew:    crew,
		}
	}
	return out
}

// sessionHit is rule 1's answer for one engine session id: the (bus, branch)
// whose rows recorded it, and how many did. More than one hit is ambiguous and
// attributes nothing.
type sessionHit struct {
	bus, branch, crewID string
	hits                int
}

// indexSessionIDs is rule 1's index: every engine session id any (bus, branch)
// recorded, built once per call so each session is one lookup.
func indexSessionIDs(buses []string, idsByBus map[string]map[string]crewIdentity) map[string]sessionHit {
	index := map[string]sessionHit{}
	for _, b := range buses {
		for br, id := range idsByBus[b] {
			for sid, c := range id.engineSessions {
				h := index[sid]
				h.bus, h.branch, h.crewID = b, br, c
				h.hits++
				index[sid] = h
			}
		}
	}
	return index
}

// byCheckout is rule 2: git names the repo, so a same-named branch in another
// repo resolves to another bus. The session's own branch wins over git's.
func byCheckout(v hub.SessionView, checkouts *checkoutResolver, byClean map[string]string, idsByBus map[string]map[string]crewIdentity) (bus, branch, crewID string, ok bool) {
	commonDir, gitBranch, ok := checkouts.resolve(v.CWD)
	if !ok {
		return "", "", "", false
	}
	branch = v.GitBranch
	if branch == "" {
		branch = gitBranch
	}
	bus, found := byClean[filepath.Join(commonDir, "crew")]
	if !found || branch == "" {
		return "", "", "", false
	}
	crewID = idsByBus[bus][branch].crew
	return bus, branch, crewID, crewID != ""
}

// byLayout is rule 3, for a reaped worktree at <org>/<repo>/<flattened
// branch>: exactly one crew branch on a bus whose repo dir ends in the same
// <org>/<repo> must flatten to the cwd's leaf.
func byLayout(cwd string, buses []string, idsByBus map[string]map[string]crewIdentity) (bus, branch, crewID string, ok bool) {
	leaf, parent := filepath.Base(cwd), lastTwo(filepath.Dir(cwd))
	hits := 0
	for _, b := range buses {
		if lastTwo(busRepoDir(b)) != parent {
			continue
		}
		for br, id := range idsByBus[b] {
			if id.crew != "" && strings.ReplaceAll(br, "/", "-") == leaf {
				hits++
				bus, branch, crewID = b, br, id.crew
			}
		}
	}
	if hits != 1 {
		return "", "", "", false
	}
	return bus, branch, crewID, true
}

// busRepoDir is the repo directory a bus belongs to: the parent of a ".git"
// common dir, else the bare repo itself.
func busRepoDir(bus string) string {
	common := filepath.Dir(filepath.Clean(bus))
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

// lastTwo is a path's last two components, "<org>/<repo>" for a repo dir.
func lastTwo(p string) string {
	return filepath.Join(filepath.Base(filepath.Dir(p)), filepath.Base(p))
}
