package hub

import "strings"

// syntheticModel is the model id Claude Code stamps on messages it wrote itself
// (an interrupt notice), which say nothing about the session's model.
const syntheticModel = "<synthetic>"

const (
	contextWindow   = 200_000
	contextWindow1M = 1_000_000
)

// contextLimits maps a model-id prefix to its context window. Only an id that
// names a version whose base window is certain belongs here: Claude Code drops
// "[1m]" from the API id, so a 5.x session's id cannot settle which window it
// runs. An unlisted id has no limit rather than a guessed one.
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
// settle it. A window smaller than the most the session has used is wrong for
// that session, so it is dropped too.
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
