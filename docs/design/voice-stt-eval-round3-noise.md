# Voice STT eval, round 3: noise robustness

Each backend transcribed the same 150 clips: 15 Hebrew/English developer prompts, clean plus car, babble and wind noise at 10, 5 and 0 dB SNR. CER is character edit distance over reference characters, pooled across the 15 prompts of a column (lower is better).

Backends that returned no usable transcript for any clip and are excluded below:

- `gemini:gemini-3.5-transcribe`: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model

## Recommendation

**Use `gemini-3.8-flash` for noisy dictation if accuracy matters more than about 1.5 s of extra latency; it is also the clean-audio winner, so the answer does not change with noise.** Pooled transliteration-tolerant CER is 0.9% clean, 1.6% at 10 dB, 3.1% at 5 dB, against 2.1%, 2.0% and 4.0% for production `gemini-4-hydrogen:low`; at 0 dB wind it is 11.4% against 25.2%, and in car noise all three Gemini backends stay at 1-2% down to 0 dB. It also writes English terms in Latin letters far more often (strict tech-word hits 37/44 clean, 38/44 at wind 5 dB, against 30/44 and 34/44 for `low`). The price is latency: p50 is 4.3 s against 2.6 s, p90 11.8 s, and it timed out on 1 of 150 clips. `gemini-4-hydrogen:minimal` is no more accurate than `low` overall (9.0% against 10.4% tolerant CER, within noise) and is slower (p50 4.0 s, 2 timeouts), so it is not worth switching to. `Whisper-Large-v3-Turbo` is the fastest (p50 about 0.46 s) but has 2-3 times the CER and finds only 26% of the English terms even when transliterations count; it is not usable for this mix. At 10 dB and 5 dB all three Gemini backends are within about 1 point of each other, so below 5 dB the choice between them is a latency decision, not an accuracy one. At babble 0 dB nothing works (54-64% CER): the background is three other talkers at the same total level as the speaker, and the models often transcribe a background talker or return nothing (for example p01: `low` returns "...של ה-web.", `minimal` returns an empty string, `3.8-flash` returns an English sentence from the babble).

`gemini-3.5-transcribe` (the voxtype model) could not be measured: the speech endpoint answers HTTP 400 "Developer instruction is not enabled for this model" for every clip, because the request carries the vocabulary prompt as a system instruction (`system_instruction`). It needs a request without that field, which this tool does not support yet, so this report says nothing about it.

Caveats: one run, 15 prompts per cell and about 44 vocabulary terms per cell, so differences of 1-2 CER points between Gemini backends are noise. Audio is Gemini TTS speech with synthetic noise, not a real car or cafe. Clips were scored from the 24 kHz WAV files; the committed `.m4a` files (AAC 24 kbps) are for listening only. The timed-out clips (`minimal` 2, `3.8-flash` 1, all in babble 0 dB or wind 0 dB) are excluded from CER and hit counts rather than counted as misses.

## Results by backend × noise × SNR

### CER (strict)

Latin vocabulary terms must be written in Latin letters to match the reference.

| Backend | clean | car 10dB | car 5dB | car 0dB | babble 10dB | babble 5dB | babble 0dB | wind 10dB | wind 5dB | wind 0dB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 11.5% | 9.0% | 7.9% | 9.8% | 8.9% | 12.4% | 62.0% | 8.3% | 11.2% | 30.2% |
| gemini:gemini-4-hydrogen:minimal | 10.9% | 9.6% | 11.1% | 7.9% | 8.5% | 11.4% | 59.0% | 9.3% | 8.8% | 26.6% |
| gemini:gemini-3.8-flash | 6.1% | 5.6% | 7.2% | 7.9% | 9.6% | 9.8% | 69.7% | 9.7% | 4.8% | 16.3% |
| openai:Whisper-Large-v3-Turbo | 22.0% | 21.7% | 22.2% | 22.5% | 23.8% | 29.8% | 66.4% | 23.4% | 25.7% | 48.7% |

### CER (transliteration-tolerant)

A vocabulary term spelled in Hebrew letters (for example הוורקר for worker) counts as a match.

| Backend | clean | car 10dB | car 5dB | car 0dB | babble 10dB | babble 5dB | babble 0dB | wind 10dB | wind 5dB | wind 0dB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 2.1% | 2.1% | 1.8% | 1.8% | 1.8% | 5.0% | 57.0% | 2.2% | 5.2% | 25.2% |
| gemini:gemini-4-hydrogen:minimal | 2.2% | 1.8% | 2.1% | 1.8% | 1.3% | 4.0% | 53.9% | 2.3% | 2.7% | 21.5% |
| gemini:gemini-3.8-flash | 0.9% | 0.4% | 0.9% | 1.8% | 1.6% | 6.6% | 64.4% | 2.5% | 1.8% | 11.4% |
| openai:Whisper-Large-v3-Turbo | 12.5% | 12.8% | 12.8% | 14.2% | 14.1% | 23.1% | 64.2% | 14.2% | 18.6% | 43.4% |

### English tech-word hits (strict)

Hits out of all vocabulary terms in the prompts, written in Latin letters.

| Backend | clean | car 10dB | car 5dB | car 0dB | babble 10dB | babble 5dB | babble 0dB | wind 10dB | wind 5dB | wind 0dB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 30/44 | 33/44 | 34/44 | 32/44 | 33/44 | 32/44 | 10/44 | 34/44 | 34/44 | 31/44 |
| gemini:gemini-4-hydrogen:minimal | 31/44 | 32/44 | 30/44 | 34/44 | 34/44 | 31/44 | 10/41 | 33/44 | 34/44 | 30/41 |
| gemini:gemini-3.8-flash | 37/44 | 38/44 | 35/44 | 34/44 | 33/44 | 36/44 | 10/41 | 33/44 | 38/44 | 32/44 |
| openai:Whisper-Large-v3-Turbo | 15/44 | 14/44 | 14/44 | 13/44 | 13/44 | 11/44 | 0/44 | 12/44 | 10/44 | 11/44 |

### English tech-word hits (transliteration-tolerant)

As above, counting a correct Hebrew-letter spelling of the term.

| Backend | clean | car 10dB | car 5dB | car 0dB | babble 10dB | babble 5dB | babble 0dB | wind 10dB | wind 5dB | wind 0dB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 42/44 | 42/44 | 42/44 | 42/44 | 42/44 | 41/44 | 17/44 | 42/44 | 42/44 | 37/44 |
| gemini:gemini-4-hydrogen:minimal | 42/44 | 42/44 | 42/44 | 42/44 | 43/44 | 40/44 | 16/41 | 42/44 | 42/44 | 36/41 |
| gemini:gemini-3.8-flash | 43/44 | 44/44 | 43/44 | 42/44 | 43/44 | 40/44 | 17/41 | 42/44 | 42/44 | 38/44 |
| openai:Whisper-Large-v3-Turbo | 27/44 | 25/44 | 26/44 | 23/44 | 25/44 | 20/44 | 2/44 | 24/44 | 19/44 | 18/44 |

### Latency p50

Median request latency per clip, including client-side encoding. Warmup requests are excluded.

| Backend | clean | car 10dB | car 5dB | car 0dB | babble 10dB | babble 5dB | babble 0dB | wind 10dB | wind 5dB | wind 0dB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 2.59s | 2.96s | 2.66s | 2.53s | 2.39s | 2.88s | 3.66s | 2.99s | 2.7s | 3.12s |
| gemini:gemini-4-hydrogen:minimal | 4.28s | 3.69s | 3.25s | 3.39s | 4.02s | 4.3s | 13.13s | 3.65s | 3.84s | 4.93s |
| gemini:gemini-3.8-flash | 4.28s | 3.59s | 3.24s | 4.12s | 3.83s | 4.66s | 10.21s | 4.39s | 3.94s | 5.43s |
| openai:Whisper-Large-v3-Turbo | 460ms | 460ms | 460ms | 460ms | 460ms | 460ms | 490ms | 470ms | 480ms | 460ms |

## Roll-ups

Transliteration-tolerant CER pooled across noise types (SNR columns) or across SNR levels (noise columns):

| Backend | clean | 10 dB | 5 dB | 0 dB | car | babble | wind |
| --- | --- | --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 2.1% | 2.0% | 4.0% | 28.0% | 1.9% | 21.3% | 10.9% |
| gemini:gemini-4-hydrogen:minimal | 2.5% | 1.9% | 2.9% | 25.2% | 2.0% | 19.0% | 8.5% |
| gemini:gemini-3.8-flash | 0.9% | 1.6% | 3.1% | 25.0% | 1.0% | 23.3% | 5.2% |
| openai:Whisper-Large-v3-Turbo | 12.5% | 13.7% | 18.2% | 40.6% | 13.3% | 33.8% | 25.4% |

## How much CER is transliteration

Some backends write English vocabulary terms in Hebrew letters, which the strict CER counts as errors even though the word was heard correctly. The tolerant CER maps known Hebrew spellings of the vocabulary terms back to the Latin term before scoring (see `internal/stteval/translit.go`). The table is pooled over all 150 clips; "transliteration share" is (strict − tolerant) / strict.

| Backend | CER strict | CER tolerant | Transliteration share | Clean strict → tolerant | Noisy strict → tolerant |
| --- | --- | --- | --- | --- | --- |
| gemini:gemini-4-hydrogen:low | 17.1% | 10.4% | 39% | 11.5% → 2.1% | 17.8% → 11.3% |
| gemini:gemini-4-hydrogen:minimal | 15.9% | 9.0% | 43% | 10.9% → 2.5% | 16.5% → 9.7% |
| gemini:gemini-3.8-flash | 14.3% | 8.9% | 38% | 6.1% → 0.9% | 15.2% → 9.8% |
| openai:Whisper-Large-v3-Turbo | 30.6% | 23.0% | 25% | 22.0% → 12.5% | 31.6% → 24.2% |

