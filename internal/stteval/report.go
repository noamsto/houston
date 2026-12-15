package stteval

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// condition is one column of the noise matrix: clean, or a noise type at an SNR.
type condition struct {
	noise string
	snr   float64
}

func (c condition) label() string {
	if c.noise == "" {
		return "clean"
	}
	return fmt.Sprintf("%s %gdB", c.noise, c.snr)
}

func matrixConditions() []condition {
	conds := []condition{{}}
	for _, typ := range NoiseTypes {
		for _, snr := range SNRLevels {
			conds = append(conds, condition{string(typ), snr})
		}
	}
	return conds
}

// cell accumulates edit counts and tech-word hits over a set of clip results.
type cell struct {
	edits, tolEdits, refLen int
	hits, tolHits, total    int
	n, errs                 int
	lat                     []time.Duration
}

func (c *cell) add(r ClipResult) {
	if r.Err != "" {
		c.errs++
		return
	}
	e, n := CER(r.Ref, r.Hyp)
	te, _ := CERTolerant(r.Ref, r.Hyp)
	c.edits += e
	c.tolEdits += te
	c.refLen += n
	c.hits += r.TechHits
	c.tolHits += r.TechHitsTol
	c.total += r.TechTotal
	c.n++
	c.lat = append(c.lat, r.Latency)
}

func pct(num, den int) string {
	if den <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", float64(num)/float64(den)*100)
}

// flag marks a value built from fewer clips because some requests failed.
func (c *cell) flag(v string) string {
	if c.errs == 0 {
		return v
	}
	return fmt.Sprintf("%s (%d failed)", v, c.errs)
}

func (c *cell) cer() string    { return c.flag(pct(c.edits, c.refLen)) }
func (c *cell) tolCER() string { return c.flag(pct(c.tolEdits, c.refLen)) }
func (c *cell) hitStr(tol bool) string {
	if c.total == 0 {
		return "—"
	}
	h := c.hits
	if tol {
		h = c.tolHits
	}
	return c.flag(fmt.Sprintf("%d/%d", h, c.total))
}
func (c *cell) p50() string {
	if len(c.lat) == 0 {
		return "—"
	}
	return c.flag(Percentile(c.lat, 50).Round(10 * time.Millisecond).String())
}

func cellFor(s BackendSummary, keep func(ClipResult) bool) *cell {
	c := &cell{}
	for _, r := range s.Results {
		if keep(r) {
			c.add(r)
		}
	}
	return c
}

func markdownTable(b *strings.Builder, header []string, rows [][]string) {
	b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat(" --- |", len(header)) + "\n")
	for _, row := range rows {
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
	b.WriteString("\n")
}

// FormatNoiseReport renders the round-3 report tables. The Recommendation
// section is a placeholder for the author to fill in from the numbers.
func FormatNoiseReport(summaries []BackendSummary) string {
	var ok, skipped []BackendSummary
	for _, s := range summaries {
		if s.Succeeded == 0 {
			skipped = append(skipped, s)
		} else {
			ok = append(ok, s)
		}
	}
	conds := matrixConditions()
	header := []string{"Backend"}
	for _, c := range conds {
		header = append(header, c.label())
	}

	matrix := func(title, note string, f func(*cell) string) string {
		var rows [][]string
		for _, s := range ok {
			row := []string{s.Name}
			for _, c := range conds {
				row = append(row, f(cellFor(s, func(r ClipResult) bool { return r.Noise == c.noise && (c.noise == "" || r.SNRdB == c.snr) })))
			}
			rows = append(rows, row)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", title, note)
		markdownTable(&b, header, rows)
		return b.String()
	}

	var b strings.Builder
	b.WriteString("# Voice STT eval, round 3: noise robustness\n\n")
	b.WriteString("Each backend transcribed the same 150 clips: 15 Hebrew/English developer prompts, clean plus car, babble and wind noise at 10, 5 and 0 dB SNR. CER is character edit distance over reference characters, pooled across the 15 prompts of a column (lower is better). A request that failed is left out of its cell and noted as \"(N failed)\", so that cell covers fewer than 15 clips.\n\n")
	if len(skipped) > 0 {
		b.WriteString("Backends that returned no usable transcript for any clip and are excluded below:\n\n")
		for _, s := range skipped {
			msg := ""
			for _, r := range s.Results {
				if r.Err != "" {
					msg = r.Err
					break
				}
			}
			fmt.Fprintf(&b, "- `%s`: %s\n", s.Name, msg)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Recommendation\n\nRECOMMENDATION_PLACEHOLDER\n\n")

	b.WriteString("## Results by backend × noise × SNR\n\n")
	b.WriteString(matrix("CER (strict)", "Latin vocabulary terms must be written in Latin letters to match the reference.", (*cell).cer))
	b.WriteString(matrix("CER (transliteration-tolerant)", "A vocabulary term spelled in Hebrew letters (for example הוורקר for worker) counts as a match.", (*cell).tolCER))
	b.WriteString(matrix("English tech-word hits (strict)", "Hits out of all vocabulary terms in the prompts, written in Latin letters.", func(c *cell) string { return c.hitStr(false) }))
	b.WriteString(matrix("English tech-word hits (transliteration-tolerant)", "As above, counting a correct Hebrew-letter spelling of the term.", func(c *cell) string { return c.hitStr(true) }))
	b.WriteString(matrix("Latency p50", "Median request latency per clip, including client-side encoding. Warmup requests are excluded.", (*cell).p50))

	b.WriteString("## Roll-ups\n\n")
	var rows [][]string
	for _, s := range ok {
		row := []string{s.Name}
		for _, f := range []func(ClipResult) bool{
			func(r ClipResult) bool { return !r.Noisy },
			func(r ClipResult) bool { return r.Noise != "" && r.SNRdB == 10 },
			func(r ClipResult) bool { return r.Noise != "" && r.SNRdB == 5 },
			func(r ClipResult) bool { return r.Noise != "" && r.SNRdB == 0 },
			func(r ClipResult) bool { return r.Noise == string(NoiseCar) },
			func(r ClipResult) bool { return r.Noise == string(NoiseBabble) },
			func(r ClipResult) bool { return r.Noise == string(NoiseWind) },
		} {
			row = append(row, cellFor(s, f).tolCER())
		}
		rows = append(rows, row)
	}
	b.WriteString("Transliteration-tolerant CER pooled across noise types (SNR columns) or across SNR levels (noise columns):\n\n")
	markdownTable(&b, []string{"Backend", "clean", "10 dB", "5 dB", "0 dB", "car", "babble", "wind"}, rows)

	b.WriteString("## How much CER is transliteration\n\n")
	b.WriteString("Some backends write English vocabulary terms in Hebrew letters, which the strict CER counts as errors even though the word was heard correctly. The tolerant CER maps known Hebrew spellings of the vocabulary terms back to the Latin term before scoring (see `internal/stteval/translit.go`). The table is pooled over all 150 clips; \"transliteration share\" is (strict − tolerant) / strict.\n\n")
	rows = nil
	for _, s := range ok {
		all := cellFor(s, func(ClipResult) bool { return true })
		clean := cellFor(s, func(r ClipResult) bool { return !r.Noisy })
		noisy := cellFor(s, func(r ClipResult) bool { return r.Noisy })
		share := "—"
		if all.edits > 0 {
			share = fmt.Sprintf("%.0f%%", float64(all.edits-all.tolEdits)/float64(all.edits)*100)
		}
		rows = append(rows, []string{s.Name, all.cer(), all.tolCER(), share, clean.cer() + " → " + clean.tolCER(), noisy.cer() + " → " + noisy.tolCER()})
	}
	markdownTable(&b, []string{"Backend", "CER strict", "CER tolerant", "Transliteration share", "Clean strict → tolerant", "Noisy strict → tolerant"}, rows)
	return b.String()
}

// FormatClipsReport renders per-clip reference text and every backend's raw
// output with its strict and tolerant CER. Clips follow manifest order.
func FormatClipsReport(m *Manifest, summaries []BackendSummary) string {
	byBackend := make([]map[string]ClipResult, len(summaries))
	for i, s := range summaries {
		byBackend[i] = make(map[string]ClipResult, len(s.Results))
		for _, r := range s.Results {
			byBackend[i][r.ID] = r
		}
	}

	var b strings.Builder
	b.WriteString("# Voice STT eval, round 3: per-clip transcripts\n\n")
	b.WriteString("Reference text and each backend's raw output per clip, with strict CER and transliteration-tolerant CER (tol). Noisy clips are in `docs/design/stt-eval-audio/round3/`.\n\n")
	clips := slices.Clone(m.Clips)
	for _, c := range clips {
		label := "clean"
		if c.Noise != "" {
			label = fmt.Sprintf("%s %gdB", c.Noise, c.SNRdB)
		}
		fmt.Fprintf(&b, "## %s (%s)\n\n", c.ID, label)
		fmt.Fprintf(&b, "Reference: %s\n\n", c.Text)
		for i, s := range summaries {
			r, found := byBackend[i][c.ID]
			switch {
			case !found:
				fmt.Fprintf(&b, "- `%s`: not run\n", s.Name)
			case r.Err != "":
				fmt.Fprintf(&b, "- `%s`: error: %s\n", s.Name, r.Err)
			default:
				fmt.Fprintf(&b, "- `%s` (CER %.1f%%, tol %.1f%%): %s\n", s.Name, r.CER*100, r.CERTol*100, r.Hyp)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Rescore recomputes the transliteration-tolerant fields of every result from
// its raw hypothesis, so a summary stays consistent with the current table in
// translit.go.
func Rescore(m *Manifest, summaries []BackendSummary) error {
	words := make(map[string][]string, len(m.Clips))
	for _, c := range m.Clips {
		words[c.ID] = c.TechWords
	}
	for i := range summaries {
		for j := range summaries[i].Results {
			r := &summaries[i].Results[j]
			if r.Err != "" {
				continue
			}
			e, n := CERTolerant(r.Ref, r.Hyp)
			r.CERTol = safeRatio(e, n)
			tw, ok := words[r.ID]
			if !ok {
				return fmt.Errorf("stteval: result %s not in manifest", r.ID)
			}
			r.TechHitsTol, _ = MatchTechWords(TolerantNormalize(r.Hyp), tw)
		}
	}
	return nil
}
