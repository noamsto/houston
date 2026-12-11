package server

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/noamsto/houston/chat"
)

// The super dispatcher replaces its own engine session at quiet points
// (`dispatcher --fresh`, the crash relaunch), and every replacement opens with
// this fixed prompt whose crew id is the crew's own, stable id. The chain of a
// super crew is the set of transcripts in the live session's directory that
// open with that prompt — a deterministic signal, not a guess at message
// content.
const handoffOpening = "Handoff: you are a fresh dispatcher session for crew "

// segment is one transcript of a chain: an older session of the same crew.
// count is the number of chat updates the file decodes to and startTS is the ms
// time of its first user turn, which places the boundary marker before the
// segment.
type segment struct {
	path    string
	count   uint64
	startTS int64
	firstID string
}

// chainInfo is one file's classification: the identity and time of its first
// user turn and the crew id that turn names ("" when it names none or the file
// holds no user turn yet).
type chainInfo struct {
	path    string
	firstID string
	startTS int64
	crew    string
}

// fileClass is one older file's classification, cached on its version.
type fileClass struct {
	size, mtime int64
	count       uint64
	startTS     int64
	firstID     string
	crew        string
}

// headClass is one older file's classification keyed by its head: the hash of
// its first line, which is written when the session is created and survives
// every append. It answers the files that cannot be a segment of the chain —
// another crew's — without decoding them, so an older transcript that never
// matches and a neighbour session still growing in the same directory are read
// once each instead of once per chat request.
type headClass struct {
	head    string
	crew    string
	startTS int64
	firstID string
}

// liveClass is the live file's classification, cached on (path, hub epoch).
type liveClass struct {
	firstID string
	startTS int64
	crew    string
}

// The chain caches are package-level (no *Server field) and share one mutex.
//
// An older transcript is immutable for a given version, so its classification —
// one decode that both counts the updates and reads the first user turn — is
// kept by (size, mtime). That entry is what keeps a matched file's count exact.
// The live transcript grows on every append, and its first user turn cannot
// change while that session lives, so it is keyed by (path, hub epoch) instead
// and never re-read while that key holds; a hub epoch bump is exactly the
// rewrite/truncation/restart where the turn can change.
//
// A second, head-keyed entry answers the files that are not segments of this
// chain without decoding them: the head (first line) is fixed for a file's
// whole life, so a file whose head names another crew — or no crew at all — can
// never become one, however much its body grows. A head entry is written ONLY
// from a positive first-user-turn classification.
//
// A no-user-turn negative is never cached on the head, for the live file or for
// an older one: a session that has just opened holds only bookkeeping lines, and
// its head is the FIRST of them, so a head entry would latch that emptiness for
// the file's whole life — the handoff prompt appended a moment later could never
// make the file a segment. The live file's negative lives in no cache at all
// (recomputed per request until it turns positive); an older file's lives on its
// version, so the file is decoded once per version and re-decoded as soon as it
// grows.
//
// A fourth map is not a classification cache: it memoizes each path spelling's
// canonical spelling, so the symlink walk is done once per path rather than once
// per scan per file.
var (
	chainMu    sync.Mutex
	chainCanon = map[string]string{}
	chainOlder = map[string]fileClass{}
	chainHead  = map[string]headClass{}
	chainLive  = map[string]liveClass{}
)

// scanChain classifies the transcripts in dir and returns the chain's older
// segments plus the live file's classification.
//
// older holds every *.jsonl in dir that is not the live file and whose first
// user turn opens with the handoff prompt for crewID, ascending by (startTS,
// path) — a segment whose time cannot be parsed sorts last — and deduped by
// path. live carries the live file's first-turn identity and time whether or
// not it names crewID (the caller needs them to place the marker and hide the
// prompt).
//
// Only a directory that cannot be listed at all is an error, and only when the
// cause is not that it does not exist: a missing transcript directory means no
// chain, the same answer as an empty one. The live transcript's own read failure
// is the other error (see scanChainEpoch). An unknown agent and an unparsable
// line degrade to empty or skipped results, so an owner's chat view never fails
// because one transcript is odd.
func scanChain(dir, agent, crewID, livePath string) (older []segment, live chainInfo, err error) {
	older, live, _, err = scanChainEpoch(dir, agent, crewID, livePath, "")
	return older, live, err
}

// scanChainEpoch is scanChain with the live session's hub epoch folded into the
// live file's cache key. A caller that knows the epoch (the thread source) passes
// it so that a rewritten live transcript is re-classified; a caller that does not
// ("" here) still gets the live classification, cached for as long as the path
// names it.
//
// scanned reports whether the directory was actually listed, which is what makes
// the returned shape a shape: a directory that is gone classifies nothing at all,
// so no caller may read its empty result as "the live session alone" — only as
// "nothing was scanned".
func scanChainEpoch(dir, agent, crewID, livePath, hubEpoch string) (older []segment, live chainInfo, scanned bool, err error) {
	reader := chat.For(agent)
	if reader == nil {
		return nil, chainInfo{}, false, nil
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return nil, chainInfo{}, false, nil // no transcripts yet is no chain
		}
		return nil, chainInfo{}, false, readErr // a permission or type failure is drift, not an empty chain
	}

	liveCanon := ""
	if livePath != "" {
		liveCanon = canonicalChainPath(livePath)
	}

	var matched []segment
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		canon := canonicalChainPath(path)
		if canon == liveCanon {
			continue // the live file is classified below, never as an older segment
		}
		if _, dup := seen[canon]; dup {
			continue
		}
		seen[canon] = struct{}{}

		class, ok := classifyChainFile(reader, path, crewID)
		if !ok || class.crew != crewID {
			continue
		}
		matched = append(matched, segment{
			path:    path,
			count:   class.count,
			startTS: class.startTS,
			firstID: class.firstID,
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if (a.startTS == 0) != (b.startTS == 0) {
			// An unknown time never precedes a known one: the front of the
			// chain is where the conversation starts, and startTS 0 is not
			// the oldest time, it is no time.
			return b.startTS == 0
		}
		if a.startTS != b.startTS {
			return a.startTS < b.startTS
		}
		return a.path < b.path
	})

	if livePath != "" {
		live = chainInfo{path: livePath}
		class, ok, classErr := classifyLiveChainFile(reader, livePath, hubEpoch)
		if classErr != nil {
			// The live transcript cannot be read at all, which is not the same answer
			// as "its first user turn has not landed yet": only this one is drift, and
			// the caller has to be able to say so. The older segments already matched
			// are still returned.
			return matched, live, true, classErr
		}
		if ok {
			live.firstID, live.startTS, live.crew = class.firstID, class.startTS, class.crew
		}
	}
	return matched, live, true, nil
}

// classifyChainFile returns one older file's classification, decoding the file
// only when neither cache can answer.
//
// The lookup order: the file's exact (size, mtime) version, then its head. A
// head whose crew is another crew (or none) is a file that cannot be a segment
// of this chain, so it is answered without decoding — a growing neighbour
// session changes its size every turn but never its first line. Anything else
// is decoded once, which is one pass over the whole file counting the updates
// and reading the first user turn at once, and both entries are stored. A
// decode that finds no user turn at all stores the version entry only.
func classifyChainFile(reader chat.Reader, path, crewID string) (fileClass, bool) {
	info, statErr := os.Stat(path)
	if statErr != nil || info.IsDir() {
		return fileClass{}, false
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()

	chainMu.Lock()
	cached, hit := chainOlder[path]
	byHead, headHit := chainHead[path]
	chainMu.Unlock()
	if hit && cached.size == size && cached.mtime == mtime {
		// A cached version is either a decode that found the first user turn
		// (firstID is that turn's id) or the no-turn negative stored below. The
		// latter is not a classification: answering it as one would let a file
		// with no user turn read as a segment when the crew id is empty.
		return cached, cached.firstID != ""
	}

	head := chainHeadHash(path)
	if head != "" && headHit && byHead.head == head && byHead.crew != crewID {
		// No count: a file that cannot match this crew is never served as a
		// segment, so no caller needs one.
		return fileClass{size: size, mtime: mtime, startTS: byHead.startTS, firstID: byHead.firstID, crew: byHead.crew}, true
	}

	class, ok, readErr := readFirstUserTurn(reader, path)
	if readErr != nil || !ok {
		// Either no user turn yet or a file this reader cannot read: not a segment
		// either way, and the negative goes on the version, never on the head. A head
		// is the file's FIRST line, so a session that opened with bookkeeping (a pi
		// `session` header, a claude `system` or `permission-mode` line) would latch
		// "no such crew" for its whole life and could never become a segment once its
		// handoff prompt lands — the same no-latch rule the live file keeps. On the
		// version it is decoded once per version and re-decoded when the file grows,
		// which is exactly when the prompt arrives.
		//
		// A read failure is a skip, never the scan's error: one unreadable transcript
		// in the project directory must not fail the owner's whole chain.
		chainMu.Lock()
		chainOlder[path] = fileClass{size: size, mtime: mtime}
		chainMu.Unlock()
		return fileClass{}, false
	}
	if class.count == 0 {
		return fileClass{}, false // a classified file always holds the turn it was classified on
	}
	class.size, class.mtime = size, mtime

	chainMu.Lock()
	chainOlder[path] = class
	if head != "" {
		chainHead[path] = headClass{head: head, crew: class.crew, startTS: class.startTS, firstID: class.firstID}
	}
	chainMu.Unlock()
	return class, true
}

// chainHeadHash hashes a transcript's first complete line, or returns "" while
// it has none or cannot be read. It is hub's own head rule restated here (that
// helper is unexported): the line is streamed in fixed-size chunks, so a huge
// first line costs no memory and no whole-file read.
func chainHeadHash(path string) string {
	f, err := os.Open(path) //nolint:gosec // the path is a transcript the run's own hook state names, never a request
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	r := bufio.NewReader(f)
	for {
		chunk, err := r.ReadSlice('\n')
		h.Write(chunk)
		if err == nil {
			return hex.EncodeToString(h.Sum(nil))
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return ""
		}
	}
}

// classifyLiveChainFile returns the live file's classification from the cache
// keyed by (path, hub epoch), reading the file at most once per key.
//
// The third result is the reader's own failure, and it is the ONE thing that
// tells a live transcript that cannot be read from one whose first user turn has
// just not been written yet: the latter is answered ok=false with no error and
// recomputed on the next request, while a failure must reach the caller as itself
// (a durable failure that stayed silent would be re-decoded on every request
// forever with nothing to show for it).
func classifyLiveChainFile(reader chat.Reader, path, hubEpoch string) (liveClass, bool, error) {
	key := path + "\x00" + hubEpoch

	chainMu.Lock()
	cached, hit := chainLive[key]
	chainMu.Unlock()
	if hit {
		return cached, true, nil
	}

	class, ok, err := readFirstUserTurn(reader, path)
	if err != nil {
		return liveClass{}, false, err
	}
	if !ok {
		return liveClass{}, false, nil // recomputed on the next request until it turns positive
	}
	live := liveClass{firstID: class.firstID, startTS: class.startTS, crew: class.crew}

	chainMu.Lock()
	chainLive[key] = live
	chainMu.Unlock()
	return live, true, nil
}

// readFirstUserTurn decodes one transcript, counting its updates and classifying
// its first user_message_chunk. A malformed line is skipped by the reader, so a
// damaged file still classifies; ok is false when the file holds no user turn at
// all, and err is the reader's own failure — the two are deliberately different
// answers, because only the second one can never become a chain.
func readFirstUserTurn(reader chat.Reader, path string) (fileClass, bool, error) {
	updates, _, _, err := reader.Read(path, chat.Cursor{})
	if err != nil {
		return fileClass{}, false, err
	}
	class := fileClass{count: uint64(len(updates))}
	for _, update := range updates {
		if update.SessionUpdate != chat.SessionUpdateUserMessageChunk {
			continue
		}
		class.firstID = update.ID
		class.startTS = update.TS
		class.crew = handoffCrew(updateText(update))
		return class, true, nil
	}
	return fileClass{}, false, nil
}

// handoffCrew returns the crew id the opening turn names, or "" when the turn
// is not a handoff prompt. The id runs to the next non-word-ish rune (the real
// prompt's comma), so a crew id that is a prefix of another — `1-2` of `1-20` —
// never matches the longer one.
func handoffCrew(text string) string {
	rest, ok := strings.CutPrefix(text, handoffOpening)
	if !ok {
		return ""
	}
	end := len(rest)
	for i, r := range rest {
		if !handoffWordish(r) {
			end = i
			break
		}
	}
	if end == 0 {
		return ""
	}
	return rest[:end]
}

// handoffWordish reports whether r can belong to a crew id
// (`<unix>-<suffix>`); any other rune ends the id.
func handoffWordish(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// updateText flattens an update's content blocks into its text.
func updateText(update chat.Update) string {
	var b strings.Builder
	for _, block := range update.Content {
		if block.Content != nil {
			b.WriteString(block.Content.Text)
		}
	}
	return b.String()
}

// canonicalChainPath resolves a transcript path to the identity one file has
// however it is spelled or aliased, so a file listed twice — or the live file
// named both by the directory and by the caller — is one entry. Paths that
// cannot be resolved fall back to their cleaned spelling.
//
// The resolved spelling is memoized under the chain mutex, keyed by the spelling
// asked for: a chain scan runs once per chat request (and once per open stream's
// tick), so walking the symlink chain per file per request is pure per-tick cost —
// the spelling of a transcript path never changes, and neither does what it
// resolves to. Only a successful resolution is memoized; a failure keeps falling
// back to the cleaned spelling, so a path that appears later is resolved properly
// instead of latching a spelling that was only missing at the time.
func canonicalChainPath(path string) string {
	chainMu.Lock()
	resolved, hit := chainCanon[path]
	chainMu.Unlock()
	if hit {
		return resolved
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		chainMu.Lock()
		chainCanon[path] = real
		chainMu.Unlock()
		return real
	}
	return filepath.Clean(path)
}
