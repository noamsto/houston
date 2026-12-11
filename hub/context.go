package hub

import "strings"

const (
	contextWindow   = 200_000
	contextWindow1M = 1_000_000
)

// contextLimits maps a model-id prefix to its context window. Only an id that
// names a version whose base window is certain belongs here: Claude 5.x can run
// the 1M window, and the transcript writes the same base id for both variants
// (Claude Code drops "[1m]" from the API id), so the id cannot settle the
// window. An unlisted id has no limit rather than a guessed one.
var contextLimits = []struct {
	prefix string
	limit  int
}{
	{"claude-3", contextWindow},
	{"claude-opus-4-", contextWindow},
	{"claude-sonnet-4-", contextWindow},
	{"claude-haiku-4-", contextWindow},
}

// contextLimit returns the model's context window, or 0 when the id does not
// settle it. A "[1m]" id is the 1M variant. A window smaller than the most the
// session has used is wrong for that session (a 1M run reported under its base
// id), so it is dropped too. A Claude 5.x base id has no limit (the API id
// cannot say which window; an explicit "[1m]" id still reports 1M), and a
// Claude 4.x run that actually uses the 1M window still reads against 200k
// until its peak passes 200k.
func contextLimit(model string, peak int) int {
	limit := 0
	switch {
	case strings.HasSuffix(model, "[1m]"):
		limit = contextWindow1M
	default:
		for _, l := range contextLimits {
			if strings.HasPrefix(model, l.prefix) {
				limit = l.limit
				break
			}
		}
	}
	if limit < peak {
		return 0
	}
	return limit
}
