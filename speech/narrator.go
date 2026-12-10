package speech

import (
	"context"
	"errors"
	"strconv"
)

var (
	// ErrNothingToSay is returned for text with nothing speakable.
	ErrNothingToSay = errors.New("nothing to say")
	// ErrNoSuchPart is returned for a part outside [0, Parts).
	ErrNoSuchPart = errors.New("no such part")
)

// Clip is one spoken part of a reply. Parts, Truncated and ETag describe the
// whole reply as it reads now; WAV is nil when NotModified.
type Clip struct {
	WAV         []byte
	Parts       int
	Truncated   bool
	ETag        string
	NotModified bool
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

// Clip returns part of text as speech. The ETag covers the part's audio and
// the reply's part count and truncation, which change as a streaming reply
// grows even when the part's own words do not. ifNoneMatch equal to the ETag
// (or its weak form) returns NotModified without synthesising or reading the
// cache.
func (n *Narrator) Clip(ctx context.Context, text string, part int, ifNoneMatch string) (Clip, error) {
	parts, truncated := Speakable(text)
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
	wav, err := n.cache.Get(ctx, key, func(ctx context.Context) ([]byte, error) {
		return n.g.Speak(ctx, n.model, n.voice, spoken)
	})
	if err != nil {
		return Clip{}, err
	}
	clip.WAV = wav
	return clip, nil
}

// Close closes the cache, stopping any synthesis in flight.
func (n *Narrator) Close() { n.cache.Close() }
