# Hebrew + English Voice Dictation STT Evaluation

Status: evaluation report. Houston's defaults and deployment config are not changed in this PR.

## 1. Context

Houston currently defaults to cloud Gemini dictation (`-gemini-transcribe-model gemini-4-hydrogen -gemini-transcribe-thinking low` in `main.go:219-220` and `server/transcribe_gemini.go`), with an optional OpenAI-compatible transcription path (`-transcribe-url` / `-transcribe-model` in `main.go:210-211` and `server/transcribe.go`).

Live latency evidence from Houston's journal (`msg=transcribe`) motivated benchmarking alternatives:

- **Dec 14 afternoon**: 160–330 KB clips took 2–4 s upstream.
- **Dec 15 since ~11:30**: 36–640 KB clips spiked to 6–60 s (including a 504 at the 60 s timeout) with no change to Houston's transcribe path.

Local evaluation ran on the host machine:

- **CPU / RAM**: AMD Ryzen AI MAX+ 395 (16 cores / 32 threads, 123.5 GB unified RAM, ~70 GiB available)
- **GPU**: Radeon 8060S integrated GPU (`gfx1151`, Vulkan)
- **NPU**: XDNA2 NPU (58 TOPS)
- **Local inference host**: Lemonade (`http://127.0.0.1:13305/api/v1`) serving `Qwen4-35B-A3B-MTP` on the GPU in `slot_pool: standard/llm` (`auto_evict: false`), with a separate `transcription` slot (`max_models.transcription: 1`).

## 2. Methodology & Synthetic Audio Limitation

### Corpus

No recorded Hebrew dictation corpus exists and real owner clips are not retained. We synthesized 15 short-to-medium Hebrew utterances styled as spoken instructions to a coding dispatcher, mixing English tech terms (`PR`, `merge`, `tmux`, `Houston`, `worker`, `CI`, `branch`, `rebase`, `diff`, `commit`, `NixOS`, `worktree`, `deploy`, `review`, `logs`, `flake`, `main`), using Houston's own Gemini TTS (`speech.Gemini.Speak`, `gemini-3.8-flash-lite-tts`, voice `Sulafat`, 24 kHz 16-bit mono WAV, 146–221 KB per clip). Three clips (`p01`, `p06`, `p12`) were also mixed with deterministic car-cabin noise (low-pass brown noise + 80/160 Hz engine rumble at 10 dB SNR) to approximate driving, for 18 clips total.

### Limitations

- **Synthetic vs. real speech**: TTS audio is cleaner, better articulated, and more uniform in pacing than real human speech—especially driving speech with road/wind noise, phone mic compression, and Hebrew accent variation on English loanwords.
- **Acoustic familiarity bias**: Because Gemini TTS generated the audio, Gemini STT models may have a slight acoustic familiarity advantage over Whisper. Real-world WER/CER will be higher for all backends, though relative rankings on mixed Hebrew+English code-switching remain informative.
- **Single cloud window**: Cloud latencies reflect a single measurement window on Dec 15 and can vary with upstream load.

### Request Parity

- **`GeminiBackend`** (`internal/stteval/backends.go`) sends Houston's exact `transcribeSystem`, `transcribePrompt`, and `DefaultVocabPrompt` glossary.
- **`OpenAIBackend`** (`internal/stteval/backends.go`) sends multipart `model`, `prompt` (glossary), and `file` matching `server/transcribe.go` (no `language` parameter).
- **Warmup**: One warmup clip (`p01`) is run per backend and excluded from stats.

### Normalization & Metrics

`NormalizeHebrew` (`internal/stteval/metrics.go`) strips niqqud (`\u0591`–`\u05C7`) and Hebrew/general punctuation, turns intra-word hyphens/maqaf into spaces (so `ה-PR` and `ה PR` match), lowercases Latin characters, and collapses whitespace. CER and WER are micro-averaged (total Levenshtein edits / total reference length). English tech-word retention counts exact normalized token matches across all 54 expected term occurrences.

## 3. Per-Backend Results

| Backend | Hardware / Host | Clips (ok/total) | Median (p50) | p90 | CER (all / clean / noisy) | WER | English Tech Words | Notes |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `gemini-3.8-flash` (`thinking=""`) | Cloud Gemini | 18/18 | 4.19s | 7.94s | 5.6% / 6.1% / 3.3% | 7.4% | 46/54 (85%) | Best accuracy; 5× faster than current default (`minimal` returned HTTP 400 and latched to `""`) |
| `gemini-4-hydrogen` (`thinking=""`) | Cloud Gemini | 18/18 | 10.07s | 22.21s | 8.1% / 9.7% / 0.0% | 10.4% | 42/54 (78%) | 2× faster & more accurate than `low` (`minimal` returned HTTP 400 and latched to `""`) |
| `gemini-4-hydrogen` (`thinking=low`, current) | Cloud Gemini | 18/18 | 21.10s | 42.87s | 10.6% / 12.7% / 0.0% | 12.9% | 38/54 (70%) | Current default; reproduces Dec 15 25–60s tail spikes |
| `Whisper-Large-v3-Turbo` | Local GPU (Vulkan, lemonade) | 18/18 | 0.46s | 0.48s | 25.1% / 27.0% / 15.1% | 38.1% | 14/54 (26%) | Fastest by far (455ms p50); coexists with `Qwen4-35B-A3B-MTP`; heavy Hebrew transliteration of English terms |
| `whisper-v3-turbo-FLM` | Local NPU (XDNA2, lemonade) | 18/18 | 3.42s | 3.63s | 24.1% / 26.4% / 12.5% | 35.6% | 14/54 (26%) | Predictable ~3.4s latency, zero GPU contention; same accuracy limits as GPU Whisper |
| `gemini-3.5-flash-lite` | Cloud Gemini | 18/18 | 1.19s | 1.39s | 46.8% / 48.7% / 36.8% | 62.4% | 20/54 (37%) | Unusable for Hebrew: hallucinates Dutch, Korean, and English |
| `gemini-transcribe-1` | Cloud Gemini | 0/18 | — | — | — | — | — | HTTP 400: `Developer instruction is not enabled for this model` (incompatible with Houston's `system_instruction`) |
| `gemini-2.5-flash` / `2.5-flash-lite` | Cloud Gemini | 0/18 | — | — | — | — | — | HTTP 404: no longer available to new users |

- **Skipped models**: `Moonshine-{Tiny,Small,Medium}-Streaming` were skipped without pulling because Moonshine is an English-focused streaming ASR family without Hebrew support.
- **Noisy vs. clean CER**: Noisy CER appears lower than clean CER because the 3 noisy variants (`p01`, `p06`, `p12`) are a subset of the 15 clips that happened to have easier phrasing for both Whisper and Gemini (e.g., `p01` and `p06` had 0% CER on `gemini-4-hydrogen` and `gemini-3.8-flash` both clean and noisy). Neither Gemini nor Whisper degraded significantly under 10 dB car rumble.

## 4. English Tech-Word Handling & Qualitative Findings

- **Gemini `gemini-3.8-flash` (46/54 = 85%)**: Transcribed 12/18 clips verbatim (0.0% CER), preserving English identifiers such as `PR`, `worker`, `merge`, `CI`, `tmux`, `worktree`, `logs`, `deploy`, `NixOS`, `rebase`, `flake`, and `review`. Its only misses were occasional Hebrew transliterations of loanwords that sound natural in Hebrew (`הבראנץ'` / `הברנצ'` for `branch`, `הדיף`/`הקומיט`/`ריוויו` in `p04`, `יוסטון` in `p14`, `הלוגים` in `p12-noisy`).
- **Local Whisper (`whisper-v3-turbo-FLM` NPU & `Whisper-Large-v3-Turbo` GPU, both 14/54 = 26%)**: Despite receiving Houston's `Vocabulary:` prompt, both Whisper variants predominantly transliterated English tech terms into Hebrew (`טי-מקס`, `היוסטון`, `הברנצ'`, `מרג'`, `קומית`, `רי-בייס`, `דיפלוי`, `פלייק`, `ווקטרי`, `פי-אר`) and occasionally mangled mixed phrases into nonsensical Hebrew (`השיא הירוק` for `ה-CI ירוק`, `הסייה נפל` for `ה-CI נפל`, `תראה להתעדיף מהקומיטה` for `תראה לי את ה-diff מה-commit`, `שהCISM לרוץ` for `שה-CI יסיים לרוץ`, `Walktree` for `worktree`). For a coding dispatcher where English identifiers matter, this causes frequent misinterpretations.
- **Lemonade GPU/NPU coexistence**: `Whisper-Large-v3-Turbo` (1.62 GB, `whispercpp` Vulkan) loaded into `slot_pool: standard/transcription` while `Qwen4-35B-A3B-MTP` remained `ready` and untouched in `slot_pool: standard/llm` (`auto_evict: false`). If local Whisper is ever chosen for offline or sub-second latency, GPU Vulkan (`Whisper-Large-v3-Turbo`, 455ms p50) is strictly superior in speed to NPU FLM (`whisper-v3-turbo-FLM`, 3.42s p50) at equivalent accuracy.

## 5. Recommendation & Exact Houston Flags

Houston's defaults and deployment config are **not changed** in this PR.

### Primary Recommendation (Accuracy + Latency Balance)

Switch Houston's Gemini dictation to **`gemini-3.8-flash`** with empty thinking level (`""`). Compared to the current default (`gemini-4-hydrogen` with `thinking=low`), this cuts median latency by **5×** (21.1s → 4.2s) and p90 by **5.4×** (42.9s → 7.9s) while simultaneously improving Hebrew CER (10.6% → 5.6%) and English tech-word retention (70% → 85%):

```fish
-gemini-transcribe-model gemini-3.8-flash -gemini-transcribe-thinking ""
```

Passing `-gemini-transcribe-thinking minimal` also works via Houston's HTTP 400 retry latch, but `""` avoids a wasted 400 round-trip on the first clip after startup.

### Alternatives (Local / Offline Latency)

If sub-second local/offline latency is prioritized over English-term spelling, use lemonade's GPU `Whisper-Large-v3-Turbo` (455ms median, zero cloud dependency, coexists with `Qwen4-35B-A3B-MTP`):

```fish
-transcribe-url http://127.0.0.1:13305/api/v1/audio/transcriptions \
  -transcribe-model Whisper-Large-v3-Turbo
```

For zero GPU memory footprint (NPU-only, 3.42s median):

```fish
-transcribe-url http://127.0.0.1:13305/api/v1/audio/transcriptions \
  -transcribe-model whisper-v3-turbo-FLM
```

## Round 2: Live

Round 2 evaluates Gemini's bidirectional WebSocket Live API (`BidiGenerateContent` via `LiveBackend` in `internal/stteval/live.go`) against the top Round 1 batch baselines on a freshly synthesized 18-clip corpus (same 15 prompts + 3 noisy variants at 10 dB SNR).

- **Machine-readable summary**: [voice-stt-eval-round2.json](voice-stt-eval-round2.json)
- **Per-clip audio & raw outputs**: [voice-stt-eval-round2-clips.md](voice-stt-eval-round2-clips.md) (playable 32 kbps mono `.m4a` clips and unnormalized `Hyp` transcripts for all 9 backends)

### Results (Fresh 18-Clip Corpus)

| Backend | Kind | Clips | Median (p50) | p90 | After-Stop (p50 / p90) | Setup (p50) | CER (all / clean / noisy) | WER | Tech Words | Cost / min |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `live:gemini-3.5-transcribe-live` | live | 18/18 | 4.682s | 5.023s | 0.418s / 0.473s | 0.097s | 14.8% / 16.1% / 7.9% | 23.8% | 32/54 (59%) | $0.0053 |
| `live:gemini-3.8-live` | live | 18/18 | 5.353s | 6.147s | 0.312s / 0.340s | 0.232s | 20.1% / 21.7% / 11.8% | 30.2% | 24/54 (44%) | $0.0045 |
| `live:gemini-transcribe-live-1` | live | 18/18 | 4.961s | 7.077s | 0.469s / 2.816s | 0.107s | 20.5% / 20.5% / 20.4% | 29.2% | 22/54 (41%) | $0.0064 |
| `live:gemini-3.1-flash-live-preview` | live | 18/18 | 5.490s | 7.916s | 0.341s / 0.375s | 0.101s | 25.3% / 26.9% / 17.1% | 37.1% | 22/54 (41%) | $0.0045 |
| `live:gemini-4-live` | live | 18/18 | 6.068s | 7.898s | 0.300s / 0.368s | 0.231s | 26.1% / 24.4% / 34.9% | 39.1% | 16/54 (30%) | $0.0045 |
| `live:gemini-2.5-flash-native-audio-latest` | live | 18/18 | 7.773s | 8.581s | 0.492s / 1.727s | 0.104s | 38.1% / 39.4% / 31.6% | 50.0% | 4/54 (7%) | $0.0045 |
| `gemini:gemini-3.8-flash` | batch | 18/18 | 4.488s | 7.893s | — | — | 8.7% / 8.9% / 7.9% | 11.9% | 42/54 (78%) | $0.0020 |
| `gemini:gemini-4-hydrogen:low` | batch | 18/18 | 2.469s | 3.208s | — | — | 8.7% / 10.5% / 0.0% | 10.9% | 41/54 (76%) | $0.0045 |
| `openai:Whisper-Large-v3-Turbo` | batch | 18/18 | 0.449s | 0.462s | — | — | 23.4% / 24.5% / 17.8% | 36.6% | 16/54 (30%) | $0.0000 |

- **Excluded / failed Live models**: `live:gemini-3.8-live-extended-thinking` rejected setup without a thinking level (`Thinking level must be specified for this model`). `live:gemini-robotics-er-2-streaming-preview` and `*-live-translate*` were skipped as non-dictation models.
- **Qualitative notes**: `live:gemini-3.5-transcribe-live` was the clearest Live winner (14.8% CER, 32/54 tech words), though it occasionally leaked non-Hebrew script characters (`ותדخود` in `p03`, `ס้วס` in `p10`). `live:gemini-2.5-flash-native-audio-latest` returned an empty transcript on `p11` and kept only 4/54 tech terms.

### Latency Semantics (`after_stop` vs. Batch) & Window Variance

- **`after_stop` vs. batch total latency**: `stteval` streams 16 kHz mono PCM in real-time 100 ms chunks, so a Live backend's total `p50` (4.68–7.77s) includes the audio clip duration itself. **`after_stop`** measures the wait from the last audio chunk sent to the final `inputTranscription` frame (0.300–0.492s median across Live models), which is the true perceived post-speech wait once a session is open—directly comparable to batch total `p50`, where upload and transcription begin only after the user stops speaking.
- **`setup` time**: `setup` (0.097–0.232s median) covers `setupComplete` after the setup frame. `stteval` opens a fresh WebSocket per clip; in production, a persistent or pre-warmed socket pays `setup` once per session.
- **Cloud latency variance across windows**: `gemini:gemini-4-hydrogen:low` dropped from 21.10s p50 (42.87s p90) in Round 1 to **2.469s p50 (3.208s p90)** in this Round 2 measurement window, confirming that Round 1 captured a severe upstream tail spike on that model while `gemini:gemini-3.8-flash` stayed steady around ~4.2–4.5s p50.

### Cloud Cost Comparison

From Google's public Gemini API pricing page (`https://ai.google.dev/gemini-api/docs/pricing`, **date read: 2026-12-15**), assuming 25 audio tokens/sec (1,500 audio tokens/min):

- **`live:gemini-3.5-transcribe-live`**: ~$0.0053/min ($3.50/1M audio input tokens)
- **`live:gemini-transcribe-live-1`**: ~$0.0064/min ($2.50/1M audio input + $15.00/1M text output at ~175 tok/min)
- **`live:gemini-4-live`**, **`live:gemini-3.8-live`**, **`live:gemini-3.1-flash-live-preview`**, **`live:gemini-2.5-flash-native-audio-latest`**: ~$0.0045/min audio input ($3.00/1M audio input tokens; Live sessions also bill silence while the WebSocket is open)
- **`gemini:gemini-3.8-flash`**: ~$0.002/min ($0.75/1M multimodal input + $3.75–$4.50/1M text output)
- **`gemini:gemini-4-hydrogen:low`**: ~$0.0045/min ($1.50/1M input + $7.50/1M output including thinking)
- **`openai:Whisper-Large-v3-Turbo`**: $0.00/min (local GPU via lemonade)

### Recommendation: Stay on Batch Gemini (Do Not Build Live Yet)

Building a Live dictation path in Houston would require non-trivial client and server plumbing:

1. Phone browser WebSocket streaming with continuous 16 kHz mono PCM capture (`AudioWorklet` / `MediaStreamTrackProcessor`) instead of one-shot `MediaRecorder` upload.
2. Proxying the bidirectional WebSocket through the Houston server to `BidiGenerateContent` (so API keys stay server-side) with session lifecycle and idle/silence management.
3. Partial-transcript streaming and reconciliation in the composer UI (handling incremental `inputTranscription` fragments and cursor/draft updates).

Against that complexity cost, Round 2 shows a clear accuracy regression and higher recurring spend:

- **Latency**: Live wins on post-speech wait (`0.30–0.49s` `after_stop` p50 vs. `2.47–4.49s` batch p50), though local GPU Whisper already hits `0.45s` batch p50 if sub-second speed is needed.
- **Accuracy**: Even the best Live model (`live:gemini-3.5-transcribe-live`) scores **14.8% CER / 59% tech words**, roughly 1.7× the error rate of batch Gemini (`gemini:gemini-3.8-flash` and `gemini:gemini-4-hydrogen:low` at **8.7% CER / 76–78% tech words**). In Gemini Live, `inputAudioTranscription` runs independently of `systemInstruction` and does not follow Houston's English vocabulary glossary, so terms like `tmux`, `Houston`, `worktree`, and `rebase` frequently fall back to Hebrew transliteration or drift.
- **Cost**: Live models cost ~$0.0045–$0.0064/min (**~2–3×** `gemini-3.8-flash` at ~$0.002/min), and open sockets continue billing audio input tokens during pauses/silence.

**Decision**: Stay on batch Gemini (`gemini-3.8-flash` with `thinking=""` recommended) rather than building Live WebSocket plumbing, unless Google adds glossary/prompt steering directly to `inputAudioTranscription`.

## 6. Reproducibility

Run the `stteval` tool (`cmd/stteval/main.go`) using a temporary directory outside the repository. Ensure `$HOUSTON_GEMINI_KEY` is exported (or pass `-gemini-key-file`):

```fish
set -l eval_dir (mktemp -d)

go run -tags tools ./cmd/stteval list-models

go run -tags tools ./cmd/stteval generate \
  -dir $eval_dir

# Round 1 (batch backends)
go run -tags tools ./cmd/stteval eval \
  -dir $eval_dir \
  -backend gemini:gemini-3.8-flash \
  -backend gemini:gemini-4-hydrogen \
  -backend gemini:gemini-4-hydrogen:low \
  -backend gemini:gemini-3.5-flash-lite \
  -backend openai:Whisper-Large-v3-Turbo \
  -backend openai:whisper-v3-turbo-FLM

# Round 2 (Gemini Live + batch baselines, with JSON export)
go run -tags tools ./cmd/stteval eval \
  -dir $eval_dir \
  -json-out $eval_dir/round2.json \
  -backend live:gemini-3.5-transcribe-live \
  -backend live:gemini-3.8-live \
  -backend live:gemini-transcribe-live-1 \
  -backend live:gemini-3.1-flash-live-preview \
  -backend live:gemini-4-live \
  -backend live:gemini-2.5-flash-native-audio-latest \
  -backend gemini:gemini-3.8-flash \
  -backend gemini:gemini-4-hydrogen:low \
  -backend openai:Whisper-Large-v3-Turbo
```
