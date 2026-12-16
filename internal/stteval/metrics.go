package stteval

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// NormalizeHebrew strips niqqud and punctuation, replaces intra-word hyphens,
// dashes, and maqaf with spaces, lowercases Latin letters, preserves Hebrew
// letters and digits, and collapses whitespace.
func NormalizeHebrew(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for _, r := range s {
		switch {
		case r == '-' || r == '\u05BE' || r == '\u2013' || r == '\u2014':
			b.WriteByte(' ')
		case r >= '\u0591' && r <= '\u05C7':
			// Strip Hebrew niqqud and cantillation marks.
		case r == '\u05F3' || r == '\u05F4':
			// Strip Hebrew geresh and gershayim.
		case r >= '\u05D0' && r <= '\u05EA':
			b.WriteRune(r)
		case unicode.IsDigit(r):
			b.WriteRune(r)
		case unicode.IsLetter(r):
			b.WriteRune(unicode.ToLower(r))
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			// Strip remaining punctuation and symbols.
		}
	}

	return strings.Join(strings.Fields(b.String()), " ")
}

// EditDistance computes the Levenshtein edit distance between two slices.
func EditDistance[T comparable](a, b []T) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}

	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			curr[j] = min(del, ins, sub)
		}
		prev, curr = curr, prev
	}

	return prev[len(b)]
}

// CER computes normalized character edit distance and reference character length.
func CER(ref, hyp string) (edits, refLen int) {
	nr := []rune(NormalizeHebrew(ref))
	nh := []rune(NormalizeHebrew(hyp))
	return EditDistance(nr, nh), len(nr)
}

// WER computes normalized word edit distance and reference word count.
func WER(ref, hyp string) (edits, refLen int) {
	wr := strings.Fields(NormalizeHebrew(ref))
	wh := strings.Fields(NormalizeHebrew(hyp))
	return EditDistance(wr, wh), len(wr)
}

// MatchTechWords checks how many normalized terms appear as exact token
// sequences in the normalized hypothesis, returning hit count and missed terms.
func MatchTechWords(hyp string, terms []string) (hits int, missed []string) {
	hypTokens := strings.Fields(NormalizeHebrew(hyp))
	for _, term := range terms {
		termTokens := strings.Fields(NormalizeHebrew(term))
		if len(termTokens) == 0 {
			continue
		}
		if containsTokenSequence(hypTokens, termTokens) {
			hits++
		} else {
			missed = append(missed, term)
		}
	}
	return hits, missed
}

func containsTokenSequence(tokens, sub []string) bool {
	if len(sub) == 1 {
		return slices.Contains(tokens, sub[0])
	}
	if len(sub) > len(tokens) {
		return false
	}
	for i := 0; i <= len(tokens)-len(sub); i++ {
		if slices.Equal(tokens[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

// Percentile computes the p-th percentile (0..100) using nearest-rank without
// mutating the input slice.
func Percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	sorted := slices.Clone(d)
	slices.Sort(sorted)

	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Ceil(p/100.0*float64(len(sorted)))) - 1
	idx = max(0, min(idx, len(sorted)-1))
	return sorted[idx]
}

// ClipResult captures the transcription result and metrics for one clip.
type ClipResult struct {
	ID          string
	Noisy       bool
	Ref         string
	Hyp         string
	NormHyp     string
	Latency     time.Duration
	Encode      time.Duration
	Upstream    time.Duration
	Setup       time.Duration
	AfterStop   time.Duration
	CER         float64
	CERTol      float64 // CER with correct transliterations of vocabulary terms accepted
	WER         float64
	TechHits    int
	TechHitsTol int // tech hits when transliterations count
	TechTotal   int
	TechMissed  []string
	// HebrewHits counts the clip's Hebrew developer terms found verbatim.
	HebrewHits  int
	HebrewTotal int
	Noise       string
	SNRdB       float64
	Err         string
}

// BackendSummary aggregates accuracy and latency metrics for one STT backend.
type BackendSummary struct {
	Name              string
	Model             string
	Thinking          string
	Kind              string
	NoThinkingLatched bool
	TotalClips        int
	Succeeded         int
	CleanSucceeded    int
	NoisySucceeded    int
	Errors            int
	WarmupErrors      int
	P50               time.Duration
	P90               time.Duration
	AfterStopP50      time.Duration
	AfterStopP90      time.Duration
	SetupP50          time.Duration
	CER               float64
	CleanCER          float64
	NoisyCER          float64
	WER               float64
	TechHits          int
	TechTotal         int
	HebrewHits        int
	HebrewTotal       int
	Results           []ClipResult
}

// FormatMarkdown renders a Markdown comparison table across backend summaries.
func FormatMarkdown(summaries []BackendSummary) string {
	hasLive := slices.ContainsFunc(summaries, func(s BackendSummary) bool { return s.Kind == "live" })
	if !hasLive && slices.ContainsFunc(summaries, func(s BackendSummary) bool { return s.HebrewTotal > 0 }) {
		return formatHebrewMarkdown(summaries)
	}
	var b strings.Builder
	if hasLive {
		b.WriteString("| Backend | Clips (ok/total) | Median (p50) | p90 | After-Stop (p50 / p90) | Setup (p50) | CER (all / clean / noisy) | WER | English Tech Words |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	} else {
		b.WriteString("| Backend | Clips (ok/total) | Median (p50) | p90 | CER (all / clean / noisy) | WER | English Tech Words |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	}
	for _, s := range summaries {
		if s.Succeeded == 0 {
			if hasLive {
				fmt.Fprintf(
					&b,
					"| %s | %d/%d | — | — | — / — | — | — / — / — | — | — |\n",
					s.Name,
					s.Succeeded,
					s.TotalClips,
				)
			} else {
				fmt.Fprintf(
					&b,
					"| %s | %d/%d | — | — | — / — / — | — | — |\n",
					s.Name,
					s.Succeeded,
					s.TotalClips,
				)
			}
			continue
		}

		cleanCER := "—"
		if s.CleanSucceeded > 0 {
			cleanCER = fmt.Sprintf("%.1f%%", s.CleanCER*100)
		}
		noisyCER := "—"
		if s.NoisySucceeded > 0 {
			noisyCER = fmt.Sprintf("%.1f%%", s.NoisyCER*100)
		}

		techStr := fmt.Sprintf("%d/%d", s.TechHits, s.TechTotal)
		if s.TechTotal > 0 {
			techPct := float64(s.TechHits) / float64(s.TechTotal) * 100
			techStr = fmt.Sprintf("%d/%d (%.0f%%)", s.TechHits, s.TechTotal, techPct)
		}
		if hasLive {
			afterStopStr := "—"
			setupStr := "—"
			if s.Kind == "live" {
				afterStopStr = fmt.Sprintf("%s / %s", s.AfterStopP50.Round(time.Millisecond), s.AfterStopP90.Round(time.Millisecond))
				setupStr = s.SetupP50.Round(time.Millisecond).String()
			}
			fmt.Fprintf(
				&b,
				"| %s | %d/%d | %s | %s | %s | %s | %.1f%% / %s / %s | %.1f%% | %s |\n",
				s.Name,
				s.Succeeded,
				s.TotalClips,
				s.P50.Round(time.Millisecond),
				s.P90.Round(time.Millisecond),
				afterStopStr,
				setupStr,
				s.CER*100,
				cleanCER,
				noisyCER,
				s.WER*100,
				techStr,
			)
		} else {
			fmt.Fprintf(
				&b,
				"| %s | %d/%d | %s | %s | %.1f%% / %s / %s | %.1f%% | %s |\n",
				s.Name,
				s.Succeeded,
				s.TotalClips,
				s.P50.Round(time.Millisecond),
				s.P90.Round(time.Millisecond),
				s.CER*100,
				cleanCER,
				noisyCER,
				s.WER*100,
				techStr,
			)
		}
	}
	return b.String()
}

// formatHebrewMarkdown renders the round-4 table: the batch columns plus the
// Hebrew-jargon hit count.
func formatHebrewMarkdown(summaries []BackendSummary) string {
	var b strings.Builder
	b.WriteString("| Backend | Clips (ok/total) | Median (p50) | p90 | CER (all / clean / noisy) | WER | English Tech Words | Hebrew Jargon |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, s := range summaries {
		if s.Succeeded == 0 {
			fmt.Fprintf(&b, "| %s | %d/%d | — | — | — / — / — | — | — | — |\n", s.Name, s.Succeeded, s.TotalClips)
			continue
		}
		cleanCER, noisyCER := "—", "—"
		if s.CleanSucceeded > 0 {
			cleanCER = fmt.Sprintf("%.1f%%", s.CleanCER*100)
		}
		if s.NoisySucceeded > 0 {
			noisyCER = fmt.Sprintf("%.1f%%", s.NoisyCER*100)
		}
		fmt.Fprintf(&b, "| %s | %d/%d | %s | %s | %.1f%% / %s / %s | %.1f%% | %s | %s |\n",
			s.Name, s.Succeeded, s.TotalClips,
			s.P50.Round(time.Millisecond), s.P90.Round(time.Millisecond),
			s.CER*100, cleanCER, noisyCER, s.WER*100,
			hitRatio(s.TechHits, s.TechTotal), hitRatio(s.HebrewHits, s.HebrewTotal))
	}
	return b.String()
}

func hitRatio(hits, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", hits, total, float64(hits)/float64(total)*100)
}
