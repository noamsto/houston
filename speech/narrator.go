package speech

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrNothingToSay is returned for text with nothing speakable.
	ErrNothingToSay = errors.New("nothing to say")
	// ErrNoSuchPart is returned for a part outside [0, Parts).
	ErrNoSuchPart = errors.New("no such part")
)

// Clip is one spoken part of a reply. Parts, Truncated and ETag describe the
// whole reply as it reads now; WAV is nil and Timing is zero when NotModified.
// Parts is the served count of parts, which may exceed MaxParts. Text is the
// part's words before the pronunciation list, set even when NotModified.
type Clip struct {
	WAV         []byte
	Text        string
	Parts       int
	Truncated   bool
	ETag        string
	NotModified bool
	Timing      ClipTiming
}

// ClipTiming reports where one clip's time went. Model and Decode are zero on a
// cache hit and when the request joined another request's synthesis.
type ClipTiming struct {
	Split, Wait, Model, Decode, Store, Evict time.Duration
	Cache                                    string // "hit", "miss" or "shared"
}

// Narrator speaks replies in one model and voice, part by part, through the
// cache.
type Narrator struct {
	g     *Gemini
	cache *Cache
	model string
	voice string
	lex   *Lexicon
}

// NewNarrator returns a narrator that synthesises with g and keeps clips in c.
func NewNarrator(g *Gemini, c *Cache, model, voice string) *Narrator {
	return &Narrator{g: g, cache: c, model: model, voice: voice}
}

// SetLexicon replaces the lexicon. Nil keeps the built-in table.
func (n *Narrator) SetLexicon(l *Lexicon) {
	n.lex = l
}

// partRamp sets the target sizes for the leading served parts. The first clip
// cannot play until the model has generated all of it, while a later part's
// synthesis hides behind the previous part's playback, so each target may be
// larger than the last. splitFirstPart may extend partRamp[0] up to
// maxFirstSentenceRunes to keep a whole sentence or clause intact. A part may
// hold MaxPartRunes, about forty seconds of speech.
var partRamp = []int{180, 300}

const (
	minFirstPartRunes     = 90
	maxFirstSentenceRunes = 280
	minClauseRunes        = 60
)

// partsFor returns the parts to serve: Speakable's parts, its first part split
// along partRamp (cut rule: splitFirstPart's) when longer. Splitting makes the
// served count up to len(partRamp) higher than Speakable's, so it may exceed
// MaxParts; words and order are unchanged.
func partsFor(text string) ([]string, bool) {
	parts, truncated := Speakable(text)
	if len(parts) == 0 {
		return parts, truncated
	}
	var out []string
	rest := parts[0]
	for _, limit := range partRamp {
		if utf8.RuneCountInString(rest) <= limit {
			break
		}
		head, tail, ok := splitFirstPart(rest, limit)
		if !ok {
			break
		}
		out = append(out, head)
		rest = tail
	}
	out = append(out, rest)
	return append(out, parts[1:]...), truncated
}

// splitFirstPart cuts p into a head and the remaining tail, preferring whole
// sentences (packing past limit up to softMax when the first sentence is
// shorter than minFirstPartRunes), keeping a single first sentence up to
// softMax intact, then falling back to a clause boundary and finally a hard
// cut. It reports false when either side would be empty.
func splitFirstPart(p string, limit int) (head, tail string, ok bool) {
	softMax := max(limit, maxFirstSentenceRunes)
	ss := sentences(p)
	var kept, rest []string
	used := 0
	for _, s := range ss {
		n := utf8.RuneCountInString(s)
		if len(kept) > 0 {
			n++ // the space joining it to the words before
		}
		if len(rest) == 0 && (used+n <= limit || (len(kept) > 0 && used < minFirstPartRunes && used+n <= softMax)) {
			kept = append(kept, s)
			used += n
			continue
		}
		rest = append(rest, s)
	}
	if len(kept) > 0 {
		head = strings.Join(kept, " ")
		tail = strings.Join(rest, " ")
	} else if len(ss) > 0 && utf8.RuneCountInString(ss[0]) <= softMax {
		head = ss[0]
		tail = strings.Join(ss[1:], " ")
	} else if h, t, ok := cutAtClause([]rune(p), limit, softMax, minClauseRunes); ok {
		head, tail = h, t
	} else {
		h, left := cutAt([]rune(p), limit)
		head, tail = strings.TrimSpace(string(h)), strings.TrimSpace(string(left))
	}
	if head == "" || tail == "" {
		return "", "", false
	}
	return head, tail, true
}

// isClausePunct reports whether c marks a clause boundary when followed by space.
func isClausePunct(c rune) bool {
	return c == ',' || c == ';' || c == ':' || c == '—' || c == '–'
}

// cutAtClause splits r at a clause punctuation mark followed by whitespace,
// searching backward from limit down to minRunes and then forward up to softMax.
func cutAtClause(r []rune, limit, softMax, minRunes int) (head, tail string, ok bool) {
	low := max(0, minRunes-1)
	splitAt := func(i int) (string, string, bool) {
		if !isClausePunct(r[i]) || !unicode.IsSpace(r[i+1]) {
			return "", "", false
		}
		h := strings.TrimSpace(string(r[:i+1]))
		t := strings.TrimSpace(string(r[i+1:]))
		if h == "" || t == "" {
			return "", "", false
		}
		return h, t, true
	}
	for i := min(limit, len(r)-1) - 1; i >= low; i-- {
		if h, t, ok := splitAt(i); ok {
			return h, t, true
		}
	}
	for i := max(limit, low); i < min(softMax, len(r)-1); i++ {
		if h, t, ok := splitAt(i); ok {
			return h, t, true
		}
	}
	return "", "", false
}

// Clip returns part of text as speech. The leading served parts are kept short
// (see partRamp), so the served count may be up to len(partRamp) higher than
// Speakable's.
// The ETag covers the part's audio and the reply's part count and truncation,
// which change as a streaming reply grows even when the part's own words do
// not. ifNoneMatch equal to the ETag (or its weak form) returns NotModified
// without synthesising or reading the cache.
func (n *Narrator) Clip(ctx context.Context, text string, part int, ifNoneMatch string) (Clip, error) {
	splitStart := time.Now()
	parts, truncated := partsFor(text)
	split := time.Since(splitStart)
	if len(parts) == 0 {
		return Clip{}, ErrNothingToSay
	}
	if part < 0 || part >= len(parts) {
		return Clip{}, ErrNoSuchPart
	}
	spoken := n.lex.Apply(parts[part])
	key := Key(n.model, n.voice, Style, spoken)
	clip := Clip{
		Text:      parts[part],
		Parts:     len(parts),
		Truncated: truncated,
		ETag:      `"` + Key(key, strconv.Itoa(len(parts)), strconv.FormatBool(truncated))[:32] + `"`,
	}
	if ifNoneMatch == clip.ETag || ifNoneMatch == "W/"+clip.ETag {
		clip.NotModified = true
		return clip, nil
	}
	var model, decode time.Duration
	wav, stats, err := n.cache.GetTimed(ctx, key, func(ctx context.Context) ([]byte, error) {
		wav, upstream, dec, err := n.g.SpeakTimed(ctx, n.model, n.voice, spoken)
		// The closure runs only in the frame that created the call, so a
		// request that joined another's synthesis reports zero.
		model, decode = upstream, dec
		return wav, err
	})
	if err != nil {
		return Clip{}, err
	}
	clip.WAV = wav
	clip.Timing = ClipTiming{
		Split:  split,
		Wait:   stats.Wait,
		Model:  model,
		Decode: decode,
		Store:  stats.Store,
		Evict:  stats.Evict,
		Cache:  cacheOutcome(stats),
	}
	return clip, nil
}

// cacheOutcome names where a clip came from.
func cacheOutcome(stats CacheStats) string {
	switch {
	case stats.Hit:
		return "hit"
	case stats.Shared:
		return "shared"
	default:
		return "miss"
	}
}

// Close closes the cache, stopping any synthesis in flight.
func (n *Narrator) Close() { n.cache.Close() }
