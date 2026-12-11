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
// (`--fresh`, a crash relaunch) and every replacement opens with this fixed
// prompt naming the crew's own stable id: that opening is what makes a
// transcript a segment of the crew's chain.
const handoffOpening = "Handoff: you are a fresh dispatcher session for crew "

// segment is one older session of the same crew. count is the chat updates its
// file decodes to; startTS (ms of its first user turn) places the marker before it.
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

// headClass is one older file's classification keyed by the hash of its first
// line, fixed for the file's whole life: it answers another crew's files without
// decoding them, so a neighbour session still growing in the same directory is read
// once rather than once per chat request.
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

// The chain caches are package-level, under one mutex. An older transcript is
// immutable per version, so its classification — one decode that counts the
// updates and reads the first user turn — is kept by (size, mtime) and keeps a
// matched file's count exact. The live transcript grows on every append but its
// first turn cannot change while the session lives, so it is keyed by (path, hub
// epoch) and never re-read while the key holds; an epoch bump is exactly the
// rewrite/truncation/restart where the turn can change.
var (
	chainMu    sync.Mutex
	chainCanon = map[string]string{}
	chainOlder = map[string]fileClass{}
	chainHead  = map[string]headClass{}
	chainLive  = map[string]liveClass{}
)

// scanChain returns the chain's older segments plus the live file's
// classification: older holds every *.jsonl in dir, but the live file, whose first
// user turn opens with the handoff prompt for crewID, ascending by (startTS, path)
// — an unparsable time sorts last — and deduped by path; live carries the live
// file's first-turn identity and time whether or not it names crewID, because the
// caller needs them to place the marker and hide the prompt.
//
// A missing dir is no chain, not an error; a dir that is there but cannot be
// listed is, and so is a live transcript the reader cannot read (scanChainEpoch).
func scanChain(dir, agent, crewID, livePath string) (older []segment, live chainInfo, err error) {
	older, live, _, err = scanChainEpoch(dir, agent, crewID, livePath, "")
	return older, live, err
}

// scanChainEpoch is scanChain with the hub epoch folded into the live file's cache
// key, so a rewritten live transcript is re-classified. scanned reports whether dir
// was listed at all: a gone dir classifies nothing, and its empty result must not
// read as "the live session alone".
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
			// startTS 0 is no time, not the oldest one: the front of the chain
			// is where the conversation starts, so an unknown time sorts last.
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
			// A read failure is drift, not the "no user turn yet" answer: the caller has
			// to be able to say so, and the matched segments still go back.
			return matched, live, true, classErr
		}
		if ok {
			live.firstID, live.startTS, live.crew = class.firstID, class.startTS, class.crew
		}
	}
	return matched, live, true, nil
}

// classifyChainFile returns one older file's classification, decoding it only when
// neither its (size, mtime) version nor its head can answer — a growing neighbour
// session changes its size every turn but never its first line. Anything else is
// one pass over the whole file counting the updates and reading the first user
// turn, and both entries are stored; a decode with no user turn stores the version
// alone.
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
		// A version entry is either a decode that found the first user turn (firstID
		// is its id) or the no-turn negative stored below, which is not a
		// classification.
		return cached, cached.firstID != ""
	}

	head := chainHeadHash(path)
	if head != "" && headHit && byHead.head == head && byHead.crew != crewID {
		// No count: a file that cannot match this crew is never served as a segment.
		return fileClass{size: size, mtime: mtime, startTS: byHead.startTS, firstID: byHead.firstID, crew: byHead.crew}, true
	}

	class, ok, readErr := readFirstUserTurn(reader, path)
	if readErr != nil || !ok {
		// A no-turn negative goes on the version, never on the head: the head is the
		// file's FIRST line, so a session that opened with bookkeeping (a pi `session`
		// header, a claude `system` line) would latch "no such crew" for its whole life
		// and could never become a segment once its handoff prompt lands. A read
		// failure is a skip, never the scan's error.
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

// chainHeadHash hashes a transcript's first complete line, or "" while it has none
// or cannot be read. It restates hub's unexported head rule, streaming the line in
// chunks so a huge first line costs no memory and no whole-file read.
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

// classifyLiveChainFile returns the live file's classification, reading it at most
// once per (path, hub epoch). The third result is the reader's own failure, the one
// thing that tells a transcript that cannot be read from one whose first user turn
// has not landed yet: the latter is ok=false with no error and is recomputed on the
// next request, while a durable failure must reach the caller as itself.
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
// its first user_message_chunk; a malformed line is skipped by the reader, so a
// damaged file still classifies. ok=false (no user turn at all) and err (the
// reader's own failure) are different answers: only the second can never become a
// chain.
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
// however it is spelled or aliased, so a file listed twice — or the live file named
// both by the directory and by the caller — is one entry.
//
// The resolution is memoized by the spelling asked for: a scan runs once per
// request and once per open stream's tick, so the symlink walk would otherwise be
// per-file per-tick cost. Only a successful resolution is memoized, and a path that
// appears later is resolved rather than latching the spelling that was missing at
// the time.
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
