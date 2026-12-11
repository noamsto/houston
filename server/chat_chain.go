package server

import (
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
// sessionID is the file's own identity (the engine's session id), count is the
// number of chat updates the file decodes to, and startTS is the ms time of its
// first user turn, which places the boundary marker before the segment.
type segment struct {
	path      string
	sessionID string
	count     uint64
	startTS   int64
	firstID   string
}

// chainInfo is one file's classification: the identity and time of its first
// user turn and the crew id that turn names ("" when it names none or the file
// holds no user turn yet). count is the file's update count for an older file
// and is left 0 for the live file, whose count is the hub ring's total.
type chainInfo struct {
	path    string
	firstID string
	startTS int64
	crew    string
	count   uint64
}

// fileClass is one older file's classification, cached on its version.
type fileClass struct {
	size, mtime int64
	count       uint64
	startTS     int64
	firstID     string
	crew        string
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
// kept by (size, mtime). The live transcript grows on every append, and its
// first user turn cannot change while that session lives, so it is keyed by
// (path, hub epoch) instead and never re-read while that key holds; a hub epoch
// bump is exactly the rewrite/truncation/restart where the turn can change.
//
// A negative result (no user turn in the file yet) is never cached: a brand-new
// session's head holds only bookkeeping lines, and the (path, epoch) key would
// otherwise latch that emptiness for the session's whole life.
var (
	chainMu    sync.Mutex
	chainOlder = map[string]fileClass{}
	chainLive  = map[string]liveClass{}
)

// scanChain classifies the transcripts in dir and returns the chain's older
// segments plus the live file's classification.
//
// older holds every *.jsonl in dir that is not the live file and whose first
// user turn opens with the handoff prompt for crewID, ascending by (startTS,
// path) and deduped by path. live carries the live file's first-turn identity
// and time whether or not it names crewID (the caller needs them to place the
// marker and hide the prompt); its count is left 0.
//
// Nothing here fails an owner's chat view: an unknown agent, a missing or
// unreadable directory and an unparsable line all degrade to empty or skipped
// results and a nil error.
func scanChain(dir, agent, crewID, livePath string) (older []segment, live chainInfo, err error) {
	return scanChainEpoch(dir, agent, crewID, livePath, "")
}

// scanChainEpoch is scanChain with the live session's hub epoch folded into the
// live file's cache key. A caller that knows the epoch (the thread source) passes
// it so that a rewritten live transcript is re-classified; a caller that does not
// ("" here) still gets the live classification, cached for as long as the path
// names it.
func scanChainEpoch(dir, agent, crewID, livePath, hubEpoch string) (older []segment, live chainInfo, err error) {
	reader := chat.For(agent)
	if reader == nil {
		return nil, chainInfo{}, nil
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		return nil, chainInfo{}, nil //nolint:nilerr // a missing transcript directory means no chain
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

		class, ok := classifyChainFile(reader, path)
		if !ok || class.crew != crewID {
			continue
		}
		matched = append(matched, segment{
			path:      path,
			sessionID: strings.TrimSuffix(entry.Name(), ".jsonl"),
			count:     class.count,
			startTS:   class.startTS,
			firstID:   class.firstID,
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].startTS != matched[j].startTS {
			return matched[i].startTS < matched[j].startTS
		}
		return matched[i].path < matched[j].path
	})

	if livePath != "" {
		live = chainInfo{path: livePath}
		if class, ok := classifyLiveChainFile(reader, livePath, hubEpoch); ok {
			live.firstID, live.startTS, live.crew = class.firstID, class.startTS, class.crew
		}
	}
	return matched, live, nil
}

// classifyChainFile returns one older file's classification, decoding the file
// only when its version changed. The decode is one pass over the whole file: it
// counts the updates and reads the first user turn at once.
func classifyChainFile(reader chat.Reader, path string) (fileClass, bool) {
	info, statErr := os.Stat(path)
	if statErr != nil || info.IsDir() {
		return fileClass{}, false
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()

	chainMu.Lock()
	cached, hit := chainOlder[path]
	chainMu.Unlock()
	if hit && cached.size == size && cached.mtime == mtime {
		return cached, true
	}

	class, ok := readFirstUserTurn(reader, path)
	if !ok {
		return fileClass{}, false // a negative classification is never cached
	}
	class.size, class.mtime = size, mtime

	chainMu.Lock()
	chainOlder[path] = class
	chainMu.Unlock()
	return class, true
}

// classifyLiveChainFile returns the live file's classification from the cache
// keyed by (path, hub epoch), reading the file at most once per key.
func classifyLiveChainFile(reader chat.Reader, path, hubEpoch string) (liveClass, bool) {
	key := path + "\x00" + hubEpoch

	chainMu.Lock()
	cached, hit := chainLive[key]
	chainMu.Unlock()
	if hit {
		return cached, true
	}

	class, ok := readFirstUserTurn(reader, path)
	if !ok {
		return liveClass{}, false // recomputed on the next request until it turns positive
	}
	live := liveClass{firstID: class.firstID, startTS: class.startTS, crew: class.crew}

	chainMu.Lock()
	chainLive[key] = live
	chainMu.Unlock()
	return live, true
}

// readFirstUserTurn decodes one transcript, counting its updates and classifying
// its first user_message_chunk. A malformed line is skipped by the reader, so a
// damaged file still classifies; a file the reader cannot open is no
// classification at all.
func readFirstUserTurn(reader chat.Reader, path string) (fileClass, bool) {
	updates, _, _, err := reader.Read(path, chat.Cursor{})
	if err != nil {
		return fileClass{}, false
	}
	class := fileClass{count: uint64(len(updates))}
	for _, update := range updates {
		if update.SessionUpdate != chat.SessionUpdateUserMessageChunk {
			continue
		}
		class.firstID = update.ID
		class.startTS = update.TS
		class.crew = handoffCrew(updateText(update))
		return class, true
	}
	return fileClass{}, false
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
func canonicalChainPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
