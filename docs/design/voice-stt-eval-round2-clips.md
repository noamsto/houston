# Round 2 Per-Clip STT Outputs (Gemini Live vs. Batch)

Per-clip inputs, playable 32 kbps mono AAC audio, and **raw** `Hyp` transcripts (before `NormalizeHebrew`) for all 9 backends evaluated on the fresh 18-clip Round-2 corpus. Backends are listed in the same order as [voice-stt-eval-round2.json](voice-stt-eval-round2.json); see [voice-stt-eval.md](voice-stt-eval.md#round-2-live) for aggregate metrics, cost analysis, and recommendations.

Each clip section reports:

- **Audio**: relative link to the encoded `.m4a` clip under `stt-eval-audio/round2/`.
- **Reference**: ground-truth Hebrew + English prompt.
- **Outputs**: engine name, CER (%), total latency in seconds (plus `after_stop` for Live backends, i.e., time from the last audio chunk sent to the final `inputTranscription` frame), and the raw hypothesis string.

## p01 (clean)

- **Audio**: [p01.m4a](stt-eval-audio/round2/p01.m4a)
- **Reference**: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- **`live:gemini-3.5-transcribe-live`** (CER 2.0%, lat 4.55s, after_stop 0.41s):
  תבדוק את ה-PR של ה-worker ותעשה merge עם ה-CI ירוק.
- **`live:gemini-3.8-live`** (CER 2.0%, lat 4.99s, after_stop 0.30s):
  תבדוק את ה-PR של ה-worker ותעשה merge עם ה-CI ירוק.
- **`live:gemini-transcribe-live-1`** (CER 26.0%, lat 6.78s, after_stop 2.62s):
  תבדוק את ה-PR של הוורקר ותעשה מרג' עם ה-CI ירוק.
- **`live:gemini-3.1-flash-live-preview`** (CER 2.0%, lat 5.14s, after_stop 0.31s):
  תבדוק את ה-PR של ה-worker ותעשה merge עם ה-CI ירוק.
- **`live:gemini-4-live`** (CER 28.0%, lat 5.91s, after_stop 0.29s):
  תבדוק את ה-PR של הוורקר ותעשה מרג' עם ה-CI הירוק.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 34.0%, lat 7.41s, after_stop 0.24s):
  תבדוק את ה-PR של הורקר ותעשה מרג' עם השיא הירוק.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 3.73s):
  תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 1.87s):
  תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- **`openai:Whisper-Large-v3-Turbo`** (CER 34.0%, lat 0.45s):
   תבדוק את הפי-אר של ה-Worker ותעשה מרדג'י מסיעי הירוק.

## p02 (clean)

- **Audio**: [p02.m4a](stt-eval-audio/round2/p02.m4a)
- **Reference**: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- **`live:gemini-3.5-transcribe-live`** (CER 35.8%, lat 4.99s, after_stop 0.45s):
  תפתח חלון טימקס חדש ותריץ את יוסטון על הברנץ' הראשי.
- **`live:gemini-3.8-live`** (CER 35.8%, lat 5.52s, after_stop 0.28s):
  תפתח חלון טימקס חדש ותריץ את יוסטון על הברנץ' הראשי.
- **`live:gemini-transcribe-live-1`** (CER 35.8%, lat 4.96s, after_stop 0.40s):
  תפתח חלון טימקס חדש ותריץ את יוסטון על הברנץ' הראשי.
- **`live:gemini-3.1-flash-live-preview`** (CER 35.8%, lat 5.78s, after_stop 0.32s):
  תפתח חלון טימקס חדש ותריץ את יוסטין על הברנץ' הראשי.
- **`live:gemini-4-live`** (CER 35.8%, lat 5.43s, after_stop 0.29s):
  תפתח חלון טימקס חדש ותריץ את יוסטון על הברנץ' הראשי.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 43.4%, lat 6.91s, after_stop 0.18s):
  תפתח חלון טימקס חדש. ותריץ את יוסטן על הברכי של
- **`gemini:gemini-3.8-flash`** (CER 13.2%, lat 10.57s):
  תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- **`gemini:gemini-4-hydrogen:low`** (CER 37.7%, lat 1.95s):
  תפתח אלון טימקס חדש, ותריץ את יוסטן על הברנש הראשי.
- **`openai:Whisper-Large-v3-Turbo`** (CER 41.5%, lat 0.46s):
   תפתח על און-טימקס חדש ותריץ את היוסטן על הברנצ' הראשי.

## p03 (clean)

- **Audio**: [p03.m4a](stt-eval-audio/round2/p03.m4a)
- **Reference**: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- **`live:gemini-3.5-transcribe-live`** (CER 6.7%, lat 4.82s, after_stop 0.39s):
  תעשה rebase ל-branch הזה מול main ותדخود מחדש.
- **`live:gemini-3.8-live`** (CER 37.8%, lat 5.39s, after_stop 0.34s):
  תעשה ריפרש לברנץ' הזה מול מיין ותדחוף מחדש.
- **`live:gemini-transcribe-live-1`** (CER 15.6%, lat 7.08s, after_stop 2.61s):
  תעשה rebase לברנץ' הזה מול main ותדחוף מחדש.
- **`live:gemini-3.1-flash-live-preview`** (CER 26.7%, lat 5.54s, after_stop 0.34s):
  תסיר rebates לסניף הזה מול main ותדחוף מחדש.
- **`live:gemini-4-live`** (CER 37.8%, lat 6.18s, after_stop 0.29s):
  תעשה ריבייס לברנץ' הזה מול מיין ותדחוף מחדש.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 37.8%, lat 8.17s, after_stop 0.73s):
  תעשה ריביס לברנץ' הזה מול מין ותדחוף מחדש.
- **`gemini:gemini-3.8-flash`** (CER 17.8%, lat 5.29s):
  תעשה rebase לבראנץ' הזה מול main ותדחף מחדש.
- **`gemini:gemini-4-hydrogen:low`** (CER 15.6%, lat 2.19s):
  תעשה rebase לברנץ' הזה מול main, ותדחוף מחדש.
- **`openai:Whisper-Large-v3-Turbo`** (CER 15.6%, lat 0.43s):
   תעשה Rebase לברנץ הזה מול Main ותדחוף מחדש.

## p04 (clean)

- **Audio**: [p04.m4a](stt-eval-audio/round2/p04.m4a)
- **Reference**: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- **`live:gemini-3.5-transcribe-live`** (CER 46.2%, lat 3.90s, after_stop 0.42s):
  תראי לי תדיפ מהקומיקס האחרון לפני שנאשה
- **`live:gemini-3.8-live`** (CER 48.1%, lat 4.46s, after_stop 0.32s):
  תראי לי תדיף מהקומיקס האחרון לפני שנה
- **`live:gemini-transcribe-live-1`** (CER 40.4%, lat 3.92s, after_stop 0.46s):
  תראה לי את הדיף מהקומיטה האחרון לפני שנה סה רוויו.
- **`live:gemini-3.1-flash-live-preview`** (CER 51.9%, lat 6.78s, after_stop 0.34s):
  טרלי תדיף מהקומיקאי האחרון, לפני שנה עשה ריוויו.
- **`live:gemini-4-live`** (CER 46.2%, lat 4.35s, after_stop 0.33s):
  תראי לי תדיף מהקומיקס האחרון לפני שנה סרביו.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 34.6%, lat 7.08s, after_stop 0.54s):
  תראה לי את הדיף מהקומית האחרון. לפני שנעשה ריבית.
- **`gemini:gemini-3.8-flash`** (CER 40.4%, lat 5.97s):
  תראה לי ת'דיף מהקומיט האחרון, לפני שנעשה ריוויו.
- **`gemini:gemini-4-hydrogen:low`** (CER 34.6%, lat 2.47s):
  תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- **`openai:Whisper-Large-v3-Turbo`** (CER 38.5%, lat 0.45s):
   תראה לי את עדיף מהקומיט האחרון, לפני שנעשה ריווייו.

## p05 (clean)

- **Audio**: [p05.m4a](stt-eval-audio/round2/p05.m4a)
- **Reference**: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- **`live:gemini-3.5-transcribe-live`** (CER 1.9%, lat 4.32s, after_stop 0.47s):
  תנקה את ה-work tree הישן ותעביר את ה-worker למשימה הבאה.
- **`live:gemini-3.8-live`** (CER 1.9%, lat 5.35s, after_stop 0.29s):
  תנקה את ה-Work Tree הישן ותעביר את ה-Worker למשימה הבאה.
- **`live:gemini-transcribe-live-1`** (CER 29.6%, lat 4.29s, after_stop 0.42s):
  תנקה את הוורק טרי הישן ותעביר את הוורקר למשימה הבאה.
- **`live:gemini-3.1-flash-live-preview`** (CER 29.6%, lat 4.79s, after_stop 0.34s):
  תנקה את הוורק טרי הישן ותעביר את הוורקר למשימה הבאה.
- **`live:gemini-4-live`** (CER 1.9%, lat 7.25s, after_stop 0.29s):
  תנקה את ה-work tree הישן ותעביר את ה-worker למשימה הבאה.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 40.7%, lat 6.99s, after_stop 0.14s):
  תנקה את הורקטרי הישן ותעביר את הורקר לשימא.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 2.79s):
  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.47s):
  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- **`openai:Whisper-Large-v3-Turbo`** (CER 1.9%, lat 0.45s):
   תנקע את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.

## p06 (clean)

- **Audio**: [p06.m4a](stt-eval-audio/round2/p06.m4a)
- **Reference**: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- **`live:gemini-3.5-transcribe-live`** (CER 9.6%, lat 5.00s, after_stop 0.45s):
  תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-3.8-live`** (CER 26.9%, lat 6.78s, after_stop 0.32s):
  תבדוק את הלוגים של ה-deploy בשרת ניקסוס ואת תגיד מה נכשל.
- **`live:gemini-transcribe-live-1`** (CER 23.1%, lat 4.96s, after_stop 0.41s):
  תבדוק את הלוגים של הדפלוי בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-3.1-flash-live-preview`** (CER 23.1%, lat 7.92s, after_stop 0.36s):
  תבדוק את הלוגים של הדפלוי בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-4-live`** (CER 26.9%, lat 6.28s, after_stop 0.30s):
  תבדוק את הלוגים של ה-deploy בשרת ניקסוס ואת תגיד מה נכשל.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 32.7%, lat 8.18s, after_stop 0.64s):
  תבדוק את הלוגז של הדפלויי בשרת ניקס OS ותגיד מה נכשל.
- **`gemini:gemini-3.8-flash`** (CER 23.1%, lat 7.89s):
  תבדוק את הלוגס של הדיפלוי בשרת NixOS ותגיד מה נכשל.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.71s):
  תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- **`openai:Whisper-Large-v3-Turbo`** (CER 13.5%, lat 0.45s):
   תבדוק את ה-Logs של הדפלוי בשרת NixOS ותגיד מה נכשל.

## p07 (clean)

- **Audio**: [p07.m4a](stt-eval-audio/round2/p07.m4a)
- **Reference**: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- **`live:gemini-3.5-transcribe-live`** (CER 41.2%, lat 4.44s, after_stop 0.40s):
  תסגור את הוואיקר בחלון טימקס ותשמור את הקومית בצד.
- **`live:gemini-3.8-live`** (CER 41.2%, lat 5.14s, after_stop 0.30s):
  תסגור את הוורקר בחלון טימקס ותשמור את הקומית בצד.
- **`live:gemini-transcribe-live-1`** (CER 37.3%, lat 6.77s, after_stop 2.72s):
  תעצור את הווקר בחלון טימקס ותשמור את הקומית בצד.
- **`live:gemini-3.1-flash-live-preview`** (CER 41.2%, lat 4.99s, after_stop 0.35s):
  תסגור את הווקר בחלון טימקס ותשמור את הקומית בצד.
- **`live:gemini-4-live`** (CER 37.3%, lat 4.92s, after_stop 0.30s):
  תעצור את הוורקר בחלון טימקס ותשמור את הקומית בצד.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 37.3%, lat 7.28s, after_stop 0.23s):
  תעצור את ה בחלון טימקס ותשמור את הקומית בצד.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 2.45s):
  תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- **`gemini:gemini-4-hydrogen:low`** (CER 13.7%, lat 3.21s):
  תעצור את ה-worker בחלון tmux ותשמור את הקומיט בצד.
- **`openai:Whisper-Large-v3-Turbo`** (CER 17.6%, lat 0.44s):
   תעצור את ה-Worker בחלון T-Max ותשמור את הקומית בצד.

## p08 (clean)

- **Audio**: [p08.m4a](stt-eval-audio/round2/p08.m4a)
- **Reference**: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- **`live:gemini-3.5-transcribe-live`** (CER 0.0%, lat 4.17s, after_stop 0.32s):
  תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- **`live:gemini-3.8-live`** (CER 15.9%, lat 4.86s, after_stop 0.34s):
  תריץ ריוויו על ה-PR החדש ותבדוק למה ה-CI נפאל.
- **`live:gemini-transcribe-live-1`** (CER 0.0%, lat 6.54s, after_stop 2.68s):
  תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- **`live:gemini-3.1-flash-live-preview`** (CER 0.0%, lat 7.17s, after_stop 0.33s):
  תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- **`live:gemini-4-live`** (CER 18.2%, lat 5.56s, after_stop 0.33s):
  תריץ רייוויו על ה-PR החדש ותבדוק למה ה-CI נפאל.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 38.6%, lat 8.10s, after_stop 1.25s):
  תריץ רווי्यू על הפאר החדש ותבדוק למה הסייע היא נפלת
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 4.96s):
  תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 1.77s):
  תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- **`openai:Whisper-Large-v3-Turbo`** (CER 43.2%, lat 0.45s):
   תריץ רוויוע לפייר החדש ותבדוק למה הסייה היא נפל.

## p09 (clean)

- **Audio**: [p09.m4a](stt-eval-audio/round2/p09.m4a)
- **Reference**: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- **`live:gemini-3.5-transcribe-live`** (CER 8.9%, lat 4.18s, after_stop 0.34s):
  תשווה את ה-diff بين שני ה-branches לפני שאנחנו עושים merge.
- **`live:gemini-3.8-live`** (CER 3.6%, lat 4.92s, after_stop 0.30s):
  תשווה את ה-diff בין שני ה-branches לפני שאנחנו עושים merge.
- **`live:gemini-transcribe-live-1`** (CER 5.4%, lat 4.19s, after_stop 0.35s):
  תשווי את ה-diff בין שני ה-branches לפני שאנחנו עושים merge.
- **`live:gemini-3.1-flash-live-preview`** (CER 42.9%, lat 6.09s, after_stop 0.37s):
  אתה שוער דיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- **`live:gemini-4-live`** (CER 3.6%, lat 5.59s, after_stop 0.30s):
  תשווה את ה-diff בין שני ה-branches לפני שאנחנו עושים merge.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 32.1%, lat 6.82s, after_stop 0.19s):
  תשווה את עדיף בין שני הברנצ'ים לפני שאנחנו עושים מרץ.
- **`gemini:gemini-3.8-flash`** (CER 12.5%, lat 5.22s):
  תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- **`gemini:gemini-4-hydrogen:low`** (CER 30.4%, lat 2.02s):
  תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- **`openai:Whisper-Large-v3-Turbo`** (CER 30.4%, lat 0.44s):
   תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרצ'

## p10 (clean)

- **Audio**: [p10.m4a](stt-eval-audio/round2/p10.m4a)
- **Reference**: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- **`live:gemini-3.5-transcribe-live`** (CER 25.0%, lat 4.78s, after_stop 0.42s):
  תעדכן את ה-flake על ניק ס้วס ותבדוק שהשירות של יוסטון עולה.
- **`live:gemini-3.8-live`** (CER 17.9%, lat 5.47s, after_stop 0.34s):
  תאתקן את ה-flake על NixOS ותבדוק שהשירות של יוסטון עולה.
- **`live:gemini-transcribe-live-1`** (CER 41.1%, lat 4.74s, after_stop 0.39s):
  תעדכן את הפלייק על ניקס או אס ותבדוק שהשירות של יוסטון עולה.
- **`live:gemini-3.1-flash-live-preview`** (CER 55.4%, lat 5.49s, after_stop 0.39s):
  אתה יכול לתת פליי על ניקס או אס ותבדוק שהשירות של יוסטון עולה.
- **`live:gemini-4-live`** (CER 17.9%, lat 7.90s, after_stop 0.33s):
  תאתקן את ה-flake על NixOS ותבדוק שהשירות של יוסטון עולה.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 33.9%, lat 7.05s, after_stop 0.23s):
  תעתכן את הפלייק על ניקס OS ותבדוק שהשירות של היוסטון עולה.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 2.89s):
  תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה.
- **`gemini:gemini-4-hydrogen:low`** (CER 10.7%, lat 2.71s):
  תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- **`openai:Whisper-Large-v3-Turbo`** (CER 23.2%, lat 0.45s):
   תעדכן את הפלייק על NixOS ותבדוק שהשירות של היוסטון עולה.

## p11 (clean)

- **Audio**: [p11.m4a](stt-eval-audio/round2/p11.m4a)
- **Reference**: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- **`live:gemini-3.5-transcribe-live`** (CER 1.9%, lat 5.12s, after_stop 0.38s):
  תפתח work tree נקי לתיקון הבאג ותעשה commit קטן וברור.
- **`live:gemini-3.8-live`** (CER 1.9%, lat 5.85s, after_stop 0.32s):
  תפתח Work Tree נקי לתיקון הבאג ותעשה commit קטן וברור.
- **`live:gemini-transcribe-live-1`** (CER 0.0%, lat 5.11s, after_stop 0.35s):
  תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור.
- **`live:gemini-3.1-flash-live-preview`** (CER 0.0%, lat 8.08s, after_stop 0.33s):
  תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור.
- **`live:gemini-4-live`** (CER 1.9%, lat 6.49s, after_stop 0.28s):
  תפתח work tree נקי לתיקון הבאג ותעשה commit קטן וברור.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 100.0%, lat 18.34s, after_stop 13.60s):
  _(empty)_
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 3.97s):
  תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור
- **`gemini:gemini-4-hydrogen:low`** (CER 11.5%, lat 3.18s):
  תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- **`openai:Whisper-Large-v3-Turbo`** (CER 23.1%, lat 0.45s):
   תפתח WorkTree-Nakki לתיקון הבג ותעשה קומית קטן וברור.

## p12 (clean)

- **Audio**: [p12.m4a](stt-eval-audio/round2/p12.m4a)
- **Reference**: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- **`live:gemini-3.5-transcribe-live`** (CER 2.0%, lat 4.80s, after_stop 0.36s):
  תשלח את ה-logs מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-3.8-live`** (CER 24.0%, lat 5.41s, after_stop 0.29s):
  תשלח את הלוגס מה-TMX לניתוח ותעשה ריבייס אם צריך.
- **`live:gemini-transcribe-live-1`** (CER 12.0%, lat 7.29s, after_stop 2.82s):
  תשלח את הלוגס מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-3.1-flash-live-preview`** (CER 12.0%, lat 5.46s, after_stop 0.30s):
  תשלח את הלוגים מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-4-live`** (CER 30.0%, lat 7.88s, after_stop 0.30s):
  תשכפל את הלוגס מה-TMX לניתוח ותעשה ריבייס אם צריך.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 28.0%, lat 7.82s, after_stop 0.25s):
  תשלח את הלוגז מה-TMX לניתוח ותעשה ריבייסים צריך.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 4.76s):
  תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 3.39s):
  תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- **`openai:Whisper-Large-v3-Turbo`** (CER 6.0%, lat 0.44s):
   תשלח את ה-logs מה-tmx לניתוח ותעשה rebaseים צריך.

## p13 (clean)

- **Audio**: [p13.m4a](stt-eval-audio/round2/p13.m4a)
- **Reference**: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- **`live:gemini-3.5-transcribe-live`** (CER 17.0%, lat 4.98s, after_stop 0.43s):
  תגיד ל-CI, הוא יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- **`live:gemini-3.8-live`** (CER 24.5%, lat 5.55s, after_stop 0.33s):
  תחכה ש-CI יסיים לרוץ ואז תעשה מרג' ודיפלוי אוטומטי.
- **`live:gemini-transcribe-live-1`** (CER 0.0%, lat 5.02s, after_stop 0.48s):
  תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- **`live:gemini-3.1-flash-live-preview`** (CER 13.2%, lat 5.65s, after_stop 0.36s):
  תרגש כשהיא יסיים לרוץ ואז תעשה merge ו deploy אוטומטי
- **`live:gemini-4-live`** (CER 26.4%, lat 6.11s, after_stop 0.33s):
  תחכי ש-CI יסיים לרוץ ואז תעשה מרג' ודיפלוי אוטומטי.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 34.0%, lat 7.79s, after_stop 0.24s):
  תחכה שהשיאה יסיייים לרוץ ואז תעשה מרג' ודיפלו אוטומטי.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 4.49s):
  תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.51s):
  תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- **`openai:Whisper-Large-v3-Turbo`** (CER 26.4%, lat 0.46s):
   תחכה שהCII יסיים לרוץ ואז תעשה מרג' ודיפלוי אוטומטי.

## p14 (clean)

- **Audio**: [p14.m4a](stt-eval-audio/round2/p14.m4a)
- **Reference**: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- **`live:gemini-3.5-transcribe-live`** (CER 30.8%, lat 4.31s, after_stop 0.47s):
  תבדוק ביוסטון איזה ווקר תקוע ותאתחל לו את ה-T-Max.
- **`live:gemini-3.8-live`** (CER 34.6%, lat 5.01s, after_stop 0.38s):
  Telemundo Houston es el worker תקוע ותאתחלו את ה-T-Max.
- **`live:gemini-transcribe-live-1`** (CER 36.5%, lat 6.78s, after_stop 2.93s):
  תבדוק ביוסטון איזה וורקר תקוע ותאתחל לו את הטימקס.
- **`live:gemini-3.1-flash-live-preview`** (CER 51.9%, lat 4.81s, after_stop 0.36s):
  Teedog ביוסטון, האם הווקר תקוע? ותתחל לו את ה-T-Max.
- **`live:gemini-4-live`** (CER 50.0%, lat 5.79s, after_stop 0.40s):
  תיווך ביוסטון איז א וורקר תקוע ותאתחלו את הטימקס.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 48.1%, lat 8.58s, after_stop 1.73s):
  תבדוק בהוסטן איזה וולקר תקוע ותתאחל את תימא.
- **`gemini:gemini-3.8-flash`** (CER 26.9%, lat 3.30s):
  תבדוק ביוסטון איזה וורקר תקוע ותאתחל לו את ה-tmux.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 3.17s):
  תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- **`openai:Whisper-Large-v3-Turbo`** (CER 36.5%, lat 0.45s):
   תבדוק ביוסטון איזה וורקר תקוע ותתחלו את ה-T-Max.

## p15 (clean)

- **Audio**: [p15.m4a](stt-eval-audio/round2/p15.m4a)
- **Reference**: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- **`live:gemini-3.5-transcribe-live`** (CER 9.3%, lat 4.68s, after_stop 0.43s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-rogue tree מהדיסק.
- **`live:gemini-3.8-live`** (CER 13.0%, lat 5.20s, after_stop 0.31s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-branch מהדיסק.
- **`live:gemini-transcribe-live-1`** (CER 1.9%, lat 4.65s, after_stop 0.39s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-work tree מהדיסק.
- **`live:gemini-3.1-flash-live-preview`** (CER 9.3%, lat 5.28s, after_stop 0.29s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-rogue tree מהדיסק.
- **`live:gemini-4-live`** (CER 9.3%, lat 6.07s, after_stop 0.28s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-rogue tree מהדיסק.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 16.7%, lat 7.77s, after_stop 0.52s):
  תסגור את ה-PR אחרי ה-review ותמחק את הורגטרי מהדיסק.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 2.54s):
  תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.28s):
  תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- **`openai:Whisper-Large-v3-Turbo`** (CER 18.5%, lat 0.50s):
   תסגור את ה-PR אחרי הריוויו ותמחק את ה-Rogtree מהדיסק.

## p01-noisy (noisy)

- **Audio**: [p01-noisy.m4a](stt-eval-audio/round2/p01-noisy.m4a)
- **Reference**: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- **`live:gemini-3.5-transcribe-live`** (CER 12.0%, lat 4.61s, after_stop 0.46s):
  תדوك את ה-PR של ה-worker ותעשה merge עם ה-CI הירוक.
- **`live:gemini-3.8-live`** (CER 2.0%, lat 4.92s, after_stop 0.29s):
  תבדוק את ה-PR של ה-worker ותעשה merge עם ה-CI ירוק.
- **`live:gemini-transcribe-live-1`** (CER 26.0%, lat 4.65s, after_stop 0.50s):
  תבדוק את ה-PR של הוורקר ותעשה מרג' עם ה-CI ירוק.
- **`live:gemini-3.1-flash-live-preview`** (CER 16.0%, lat 5.15s, after_stop 0.31s):
  תעבוד קצת על ה-PR של ה-worker ותעשה merge עם ה-CI ירוק.
- **`live:gemini-4-live`** (CER 34.0%, lat 5.07s, after_stop 0.33s):
  תביא דוק את ה-PR של הוורקר ותעשה מרג' עם ה-CI הירוק.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 34.0%, lat 7.77s, after_stop 0.60s):
  תבדוק את ה-PR של הווקר ותעשה מרג' עם השיא הירוק.
- **`gemini:gemini-3.8-flash`** (CER 14.0%, lat 5.16s):
  תבדוק את ה-PR של הוורקר ותעשה merge אם ה-CI ירוק.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.81s):
  תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- **`openai:Whisper-Large-v3-Turbo`** (CER 34.0%, lat 0.46s):
   תבדוק את הפי-אר של ה-Worker ותעשה מרדג'י מסיעי הירוק.

## p06-noisy (noisy)

- **Audio**: [p06-noisy.m4a](stt-eval-audio/round2/p06-noisy.m4a)
- **Reference**: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- **`live:gemini-3.5-transcribe-live`** (CER 9.6%, lat 5.02s, after_stop 0.48s):
  תבדוק את הלוגס של ה-deploy בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-3.8-live`** (CER 9.6%, lat 6.15s, after_stop 0.33s):
  תבדוק את הלוגס של ה-deploy בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-transcribe-live-1`** (CER 23.1%, lat 5.04s, after_stop 0.50s):
  תבדוק את הלוגס של הדפלוי בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-3.1-flash-live-preview`** (CER 23.1%, lat 5.63s, after_stop 0.34s):
  תבדוק את הלוגים של הדפלוי בשרת NixOS ותגיד מה נכשל.
- **`live:gemini-4-live`** (CER 42.3%, lat 8.02s, after_stop 0.37s):
  תבדוק את הלוגס של הדפלוי בשרת ניקס או אס ותגיד מה נכשל.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 32.7%, lat 8.48s, after_stop 0.93s):
  תבדוק את הלוגז של הדפלויי בשרת ניקס OS ותגיד מה נכשל.
- **`gemini:gemini-3.8-flash`** (CER 9.6%, lat 5.38s):
  תבדוק את הלוגס של ה-deploy בשרת NixOS ותגיד מה נכשל
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.18s):
  תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- **`openai:Whisper-Large-v3-Turbo`** (CER 13.5%, lat 0.46s):
   תבדוק את ה-Logs של הדפלוי בשרת NixOS ותגיד מה נכשל.

## p12-noisy (noisy)

- **Audio**: [p12-noisy.m4a](stt-eval-audio/round2/p12-noisy.m4a)
- **Reference**: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- **`live:gemini-3.5-transcribe-live`** (CER 2.0%, lat 4.80s, after_stop 0.35s):
  תשלח את ה-logs מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-3.8-live`** (CER 24.0%, lat 5.51s, after_stop 0.29s):
  תשלח את הלוגס מה-TMX לניתוח ותעשה ריבייס אם צריך.
- **`live:gemini-transcribe-live-1`** (CER 12.0%, lat 4.92s, after_stop 0.47s):
  תשלח את הלוגים מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-3.1-flash-live-preview`** (CER 12.0%, lat 5.46s, after_stop 0.32s):
  תשלח את הלוגס מה-TMX לניתוח ותעשה rebase אם צריך.
- **`live:gemini-4-live`** (CER 28.0%, lat 6.39s, after_stop 0.28s):
  תשלח את הלוגס מה-TMX לניתוח ותעשה ריבייסים אם צריך.
- **`live:gemini-2.5-flash-native-audio-latest`** (CER 28.0%, lat 7.97s, after_stop 0.49s):
  תשלח את הלוגז מה-TMX לניתוח ותעשה ריבייסים צריך.
- **`gemini:gemini-3.8-flash`** (CER 0.0%, lat 2.59s):
  תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- **`gemini:gemini-4-hydrogen:low`** (CER 0.0%, lat 2.01s):
  תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- **`openai:Whisper-Large-v3-Turbo`** (CER 6.0%, lat 0.44s):
   תשלח את ה-logs מה-TMX לניתוח ותעשה rebaseים צריך.
