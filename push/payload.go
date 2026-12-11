package push

import (
	"strings"
	"unicode/utf8"
)

// Payload is the body of one push, and the shape ui/public/sw.js reads: a title
// and body to show, a tag that collapses repeats of the same run and kind, and
// the URL to open when the owner taps it.
//
// It is deliberately only these four fields. A push crosses a third-party push
// service (Apple, FCM, Mozilla) and lands in a notification centre, so it
// carries the flattened one-line summary the notifier built: the run's own
// activity or question text, first 120 runes, unredacted — a secret that appears
// in that text is sent to the push service. It never carries the run's endpoint
// or key material, and the URL is the run's real chat path, so the tap lands on
// the content itself: the payload is a teaser for that content, not a sanitized
// copy of it.
type Payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
}

const (
	// maxBodyRunes is how much of the body survives. The clamp counts runes, so
	// a Hebrew or emoji body is cut at a character boundary and stays valid
	// UTF-8; a byte-wise clamp would leave a broken tail that some platforms
	// replace with U+FFFD and others refuse to show.
	maxBodyRunes = 120

	// The fixed sentences a run with no text falls back to, so a notification is
	// never blank.
	replyEmptyBody = "replied"
	needsEmptyBody = "waiting on you"

	// Tag prefixes. The notification centre collapses by tag, which is all the
	// task needs, so no push ever carries a Topic header (RFC 8030 caps Topic at
	// 32 base64url characters and a rejected Topic would prune a healthy
	// device).
	tagPrefix = "houston-run:"
	tagReply  = ":reply"
	tagNeeds  = ":needs"

	// chatPath is the chat tab of a run in the SPA's hash router, so the tap
	// lands on the conversation the notification is about.
	chatPathPrefix = "/#/fleet/"
	chatPathSuffix = "/chat"
)

// ReplyPayload builds the "the agent replied to you" push: the notifier passes
// the run's flattened title and the activity text it read, and the run id ties
// the notification to the run's chat.
func ReplyPayload(title, body, runID string) Payload {
	return Payload{
		Title: title,
		Body:  clampBody(body, replyEmptyBody),
		Tag:   tagPrefix + runID + tagReply,
		URL:   chatPathPrefix + runID + chatPathSuffix,
	}
}

// NeedsPayload builds the "this run needs you" push: the title the notifier has
// already suffixed, the question or attention text, and the run id.
func NeedsPayload(title, body, runID string) Payload {
	return Payload{
		Title: title,
		Body:  clampBody(body, needsEmptyBody),
		Tag:   tagPrefix + runID + tagNeeds,
		URL:   chatPathPrefix + runID + chatPathSuffix,
	}
}

// clampBody returns body cut to at most maxBodyRunes runes, or fallback when
// there is nothing to show. The cut is at a rune boundary, so the result is
// always valid UTF-8 as long as the input was; a body that is only whitespace
// counts as empty, because it would render as a blank notification.
func clampBody(body, fallback string) string {
	if strings.TrimSpace(body) == "" {
		return fallback
	}
	if utf8.RuneCountInString(body) <= maxBodyRunes {
		return body
	}
	// Ranging decodes one rune at a time: cutting after the 120th rune cannot
	// split a multi-byte character and cannot land mid-cluster on a byte index.
	count := 0
	for i := range body {
		if count == maxBodyRunes {
			return body[:i]
		}
		count++
	}
	return body
}
