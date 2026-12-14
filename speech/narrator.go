package speech

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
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
// Parts is the served count of parts, which may exceed MaxParts.
type Clip struct {
	WAV         []byte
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

// partRamp caps the leading served parts. The first clip cannot play until the
// model has generated all of it, while a later part's synthesis hides behind
// the previous part's playback, so each cap may be larger than the last. A part
// may hold MaxPartRunes, about forty seconds of speech.
var partRamp = []int{100, 300}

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

// splitFirstPart cuts p into a head of at most limit runes and the
// remaining tail, preferring a sentence boundary and falling back to a hard
// cut when not even the first sentence fits. It reports false when either side
// would be empty.
func splitFirstPart(p string, limit int) (head, tail string, ok bool) {
	var kept, rest []string
	used := 0
	for _, s := range sentences(p) {
		n := utf8.RuneCountInString(s)
		if len(kept) > 0 {
			n++ // the space joining it to the words before
		}
		if len(rest) == 0 && used+n <= limit {
			kept = append(kept, s)
			used += n
			continue
		}
		rest = append(rest, s)
	}
	if len(kept) == 0 {
		h, left := cutAt([]rune(p), limit)
		head, tail = strings.TrimSpace(string(h)), strings.TrimSpace(string(left))
	} else {
		head = strings.Join(kept, " ")
		tail = strings.Join(rest, " ")
	}
	if head == "" || tail == "" {
		return "", "", false
	}
	return head, tail, true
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
