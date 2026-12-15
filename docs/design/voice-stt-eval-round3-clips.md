# Voice STT eval, round 3: per-clip transcripts

Reference text and each backend's raw output per clip, with strict CER and transliteration-tolerant CER (tol). Noisy clips are in `docs/design/stt-eval-audio/round3/`.

## p01 (clean)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 14.0%, tol 0.0%): תבדוק את ה-PR של הוורקר ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 6.0%, tol 6.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם ה-CI ירוק.


## p01-car-10db (car 10dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker, ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 14.0%, tol 14.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם השיאה ירוק.


## p01-car-5db (car 5dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 12.0%, tol 12.0%):  תבדוק את ה-PR של ה-Worker ותעשה Merge עם השיאה הירוק.


## p01-car-0db (car 0dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 14.0%, tol 14.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם השיאה ירוק.


## p01-babble-10db (babble 10dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 6.0%, tol 6.0%):  תבדוק את ה-PR של ה-Walker ותעשה merge עם ה-CI ירוק.


## p01-babble-5db (babble 5dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker, ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 14.0%, tol 14.0%):  תבדוק את ה-PR של ה-Walker ותעשה merge עם ה-CI-R.


## p01-babble-0db (babble 0dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 58.0%, tol 58.0%): תבדוק את ה-PR של ה-web.
- `gemini:gemini-4-hydrogen:minimal` (CER 100.0%, tol 100.0%): 
- `gemini:gemini-3.8-flash` (CER 88.0%, tol 88.0%): Do get up earlier, she said, get a semi-early alarm.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 48.0%, tol 48.0%):  תשדוק את הבריה של הוות, ותעשה מרדג' נעשה הירון.


## p01-wind-10db (wind 10dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 16.0%, tol 16.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם השיאה הירוק.


## p01-wind-5db (wind 5dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 16.0%, tol 16.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם השיאה הירוק.


## p01-wind-0db (wind 0dB)

Reference: תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 20.0%, tol 20.0%):  תבדוק את ה-PR של ה-Walker ותעשה Merge עם ה-CI ה-Yerun.


## p02 (clean)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הברנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.6%, tol 30.2%):  תפתח חלון טיימוקס חדש ותריץ את היוסטון על הברנצ' הראשי.


## p02-car-10db (car 10dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הברנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הברנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.6%, tol 30.2%):  תפתח חלון טיימוקס חדש ותריץ את היוסטון על הברנצ' הראשי.


## p02-car-5db (car 5dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.6%, tol 30.2%):  תפתח חלון טיימוקס חדש ותריץ את היוסטון על הברנצ' הראשי.


## p02-car-0db (car 0dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.6%, tol 30.2%):  תפתח חלון תאימוקס חדש ותריץ את היוסטון על הברנצ' הראשי.


## p02-babble-10db (babble 10dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 41.5%, tol 32.1%):  תפתח חלון טיימוקס חדש ותריץ את היוסטון על הברנצה הראשית.


## p02-babble-5db (babble 5dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 45.3%, tol 35.8%):  תפתח חלונטי מופס חדש ותריץ את היוסטון על הברנצה הראשונה.


## p02-babble-0db (babble 0dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 37.7%, tol 28.3%): תפתח חלון tmux חדש ותריץ את crew skin על הבראנץ' של הקודקס.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.0%, tol 20.8%): תפתח חלון tmux חדש ותריץ את crew scan על הבראנץ' הקיים.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 49.1%, tol 49.1%):  נפתח חלון דוגש חדש ותריץ את תוסקן על אברד שרשקתורת


## p02-wind-10db (wind 10dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 15.1%, tol 1.9%): פתח חלון tmux חדש, ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 37.7%, tol 28.3%):  תפתח חלון טיימוס חדש ותריץ את היוסטון על הברנצ' הראשי.


## p02-wind-5db (wind 5dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הברנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.6%, tol 17.0%):  תפתח חלון T-Move's חדש ותריץ את היוסטון על הברנץ הראשון.


## p02-wind-0db (wind 0dB)

Reference: תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.8-flash` (CER 13.2%, tol 0.0%): תפתח חלון tmux חדש ותריץ את houston על הבראנץ' הראשי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 20.8%, tol 20.8%):  תפתח חלון Timlux חדש ותריץ את Houston על המרנץ הראשון.


## p03 (clean)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 15.6%, tol 0.0%): תעשה rebase לברנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.8%, tol 2.2%):  תעשה Re-Base לברנץ' הזה מול Main ותדחוף מחדש.


## p03-car-10db (car 10dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תעשה rebase ל-branch הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תעשה rebase ל-branch הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.8%, tol 2.2%):  תעשה Re-Base לברנץ' הזה מול Main ותדחוף מחדש.


## p03-car-5db (car 5dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 28.9%, tol 0.0%): תעשה ריבייס לברנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 37.8%, tol 0.0%): תעשה ריבייס לבראנץ' הזה מול מיין ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 26.7%, tol 2.2%):  תעשה Re-Base לברנץ' הזה מול מיין ותדחוף מחדש.


## p03-car-0db (car 0dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 28.9%, tol 0.0%): תעשה ריבייס לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 26.7%, tol 11.1%):  תעשה Re-Base לברנץ' הזה מול מייל ותדחוף מחדש.


## p03-babble-10db (babble 10dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 15.6%, tol 0.0%): תעשה rebase לברנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 28.9%, tol 0.0%): תעשה ריבייס לברנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 28.9%, tol 0.0%): תעשה ריבייס לברנץ' הזה מול main ותדחוף מחדש
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 37.8%, tol 8.9%):  תעשה ריבייס לברנץ' הזה מול מייל ותדחוף מחדש.


## p03-babble-5db (babble 5dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 40.0%, tol 17.8%):  תעשה ריבייס למרנג' הזה מול מיין ותתחוף מחדש.


## p03-babble-0db (babble 0dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 35.6%, tol 20.0%): תעשה rebase לבראנץ' הזה מולם ותדחוף אותו.
- `gemini:gemini-4-hydrogen:minimal` (CER 37.8%, tol 22.2%): תעשה rebase לבראנץ' הזה מול ה-main ותדחוף ל-GitHub.
- `gemini:gemini-3.8-flash` (CER 24.4%, tol 8.9%): תעשה rebase לבראנץ' הזה מול dev ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 57.8%, tol 57.8%):  ג'קל: תעשה ריבי סלברן שזה מולה עזור ותדחוף מחנך.


## p03-wind-10db (wind 10dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תעשה rebase ל-branch הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.8-flash` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 26.7%, tol 2.2%):  תעשה Re-Base לברנץ' הזה מול מיין ותדחוף מחדש.


## p03-wind-5db (wind 5dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 31.1%, tol 15.6%): תעשה rebase לבראנץ' הזה מול main, ותדחוף ב-force.
- `gemini:gemini-4-hydrogen:minimal` (CER 15.6%, tol 0.0%): תעשה rebase לבראנץ' הזה מול main ותדחוף מחדש
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעשה rebase ל-branch הזה מול main ותדחוף מחדש
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.8%, tol 2.2%):  תעשה Re-Base לברנץ' הזה מול Main ותדחוף מחדש.


## p03-wind-0db (wind 0dB)

Reference: תעשה rebase ל-branch הזה מול main ותדחוף מחדש

- `gemini:gemini-4-hydrogen:low` (CER 26.7%, tol 11.1%): תעשה rebase לברנץ' הזה מול main ותדחוף.
- `gemini:gemini-4-hydrogen:minimal` (CER 26.7%, tol 11.1%): תעשה rebase לבראנץ' הזה מול main ותדחוף
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעשה rebase ל-branch הזה מול main ותדחוף מחדש.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 46.7%, tol 8.9%):  תעשה ריבייס לברנץ' הזה מול מיין ותקוף נחש.


## p04 (clean)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 13.5%):  תראה לי את הדיף מהקומית האחרון, לפני שנעשה ריוויו.


## p04-car-10db (car 10dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 23.1%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה review.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 13.5%):  תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.


## p04-car-5db (car 5dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון, לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 13.5%):  תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.


## p04-car-0db (car 0dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 13.5%):  תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.


## p04-babble-10db (babble 10dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 23.1%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה review.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון, לפני שנעשה review.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 13.5%):  תראה לי את הדיף מהקומית האחרון לפני שנעשה ריוויו.


## p04-babble-5db (babble 5dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 21.2%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריבייס.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 21.2%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריבייס.
- `gemini:gemini-3.8-flash` (CER 1.9%, tol 1.9%): תראה לי את ה-diff מה-commit האחרון, לפני שנעשה reviews.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 25.0%):  תראה לי את הדיף מהקומט האחרון, לפני שנעשה ריביוס.


## p04-babble-0db (babble 0dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 86.5%, tol 86.5%): interessiert die Katalogs mehr internationale
- `gemini:gemini-4-hydrogen:minimal` (CER 57.7%, tol 57.7%): תראה לי את ה... כל מי ש... את הקטלוג מה את...
- `gemini:gemini-3.8-flash` (CER 82.7%, tol 82.7%): Can I enter the diff with no commit message?
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 76.9%, tol 76.9%):  תראה לי את הדף מהקומיטי השראה.
 תראה לי את הדף מהקומיטי השראה.


## p04-wind-10db (wind 10dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה רוויו.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריביו.
- `gemini:gemini-3.8-flash` (CER 36.5%, tol 15.4%): תראי לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 25.0%):  תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוווו.


## p04-wind-5db (wind 5dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון, לפני שנעשה ריוויו.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 13.5%, tol 13.5%): תראה לי את ה-diff מהקומיט האחרון, לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 25.0%):  תראה לי את הדיף מהקומית האחרון, לפני שנעשה ריבי.


## p04-wind-0db (wind 0dB)

Reference: תראה לי את ה-diff מה-commit האחרון לפני שנעשה review

- `gemini:gemini-4-hydrogen:low` (CER 13.5%, tol 13.5%): תראה לי את ה-diff מהקומיט האחרון לפני שנעשה review.
- `gemini:gemini-4-hydrogen:minimal` (CER 34.6%, tol 13.5%): תראה לי את הדיף מהקומיט האחרון לפני שנעשה ריוויו.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תראה לי את ה-diff מה-commit האחרון, לפני שנעשה review.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 46.2%, tol 46.2%):  טוב, אין לי את הדף מהקומית האחרון, לפני שנעשה ריבי.


## p05 (clean)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 0.0%, tol 0.0%):  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-car-10db (car 10dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 0.0%, tol 0.0%):  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-car-5db (car 5dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 0.0%, tol 0.0%):  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-car-0db (car 0dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 0.0%, tol 0.0%):  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-babble-10db (babble 10dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה worktree הישן ותעביר את ה worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 1.9%, tol 1.9%):  תנקי את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-babble-5db (babble 5dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 1.9%, tol 1.9%): ותנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 63.0%, tol 63.0%): מי שבאמת הדהד את הדברים שהיו שם, והעביר את הדברים קדימה למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 18.5%, tol 18.5%):  תנקי את ה-worktrea yashan ותעביר את ה-worker למשימה בה.


## p05-babble-0db (babble 0dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 85.2%, tol 85.2%): Can we clean up the worktrees in the garage?
- `gemini:gemini-4-hydrogen:minimal` (CER 68.5%, tol 68.5%): clean the worktree, clear the worktree
- `gemini:gemini-3.8-flash` (CER 42.6%, tol 42.6%): תעביר את ה-worktree למשימה הבאה, תפתח חלון, תעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 88.9%, tol 88.9%):  Denikim, the worktreet, Shre, Tidakhalo, and Anshan, Yashan, Vittemaba.


## p05-wind-10db (wind 10dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 0.0%, tol 0.0%):  תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-wind-5db (wind 5dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן, ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 1.9%, tol 1.9%):  תנקי את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.


## p05-wind-0db (wind 0dB)

Reference: תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה

- `gemini:gemini-4-hydrogen:low` (CER 87.0%, tol 87.0%): Didn't I clear the worktree, Aleesha? Then, I clear the worker alongside.
- `gemini:gemini-4-hydrogen:minimal` (CER 75.9%, tol 75.9%): Dedicate a worktree location, that have the worker lives inside.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 79.6%, tol 79.6%):  Denokie ete worktree ale-shane, ve ta'avule ete worker lo misimaba.


## p06 (clean)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-4-hydrogen:minimal` (CER 5.8%, tol 5.8%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נשבר.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 15.4%, tol 1.9%):  תבדוק את ה-logs של הדיפלוי בשרת NixOS ותגיד מהנכשל.


## p06-car-10db (car 10dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.8-flash` (CER 23.1%, tol 0.0%): תבדוק את הלוגס של הדיפלוי בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 13.5%, tol 0.0%):  תבדוק את ה-logs של הדיפלוי בשרת NixOS ותגיד מה נכשל.


## p06-car-5db (car 5dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.8-flash` (CER 9.6%, tol 0.0%): תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.3%, tol 3.8%):  תבדור את ה-logs של הדיפלוי בשרת NixOS ותגיד מהנכשל.


## p06-car-0db (car 0dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 13.5%, tol 0.0%):  תבדוק את ה-logs של הדיפלוי בשרת NixOS ותגיד מה נכשל.


## p06-babble-10db (babble 10dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-4-hydrogen:minimal` (CER 5.8%, tol 5.8%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נשבר.
- `gemini:gemini-3.8-flash` (CER 9.6%, tol 0.0%): תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 15.4%, tol 1.9%):  תבדור את ה-logs של הדיפלוי בשרת NixOS ותגיד מה נכשל.


## p06-babble-5db (babble 5dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 11.5%): תבדוק את ה-logs של ה-deploy בשרת של NixOS ותגיד מה נשבר.
- `gemini:gemini-4-hydrogen:minimal` (CER 9.6%, tol 9.6%): תבדוק את ה-logs של ה-deploy בשרת ה-NixOS ותגיד מה נשבר.
- `gemini:gemini-3.8-flash` (CER 9.6%, tol 0.0%): תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 19.2%, tol 5.8%):  תבדור את ה-logs של הדיפלוי בשרת NixOS ותגיד מה נחשך.


## p06-babble-0db (babble 0dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 34.6%, tol 25.0%): תבדוק את הלוג של ה-deploy בשרת NixOS דרך Tailscale.
- `gemini:gemini-4-hydrogen:minimal` (CER 40.4%, tol 17.3%): תבדוק את הלוגים של הדיפלוי בשרת NixOS ותגיד לי מה השגיאה
- `gemini:gemini-3.8-flash` (CER 57.7%, tol 34.6%): תסגור את הלוג של הדיפלוי בשרת, נקווה שזה יגמר עכשיו.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 57.7%, tol 57.7%):  תדור את הלוריס של הדיטלוי בשרת נקצועי ולעימצע.


## p06-wind-10db (wind 10dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 5.8%, tol 5.8%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נשבר.
- `gemini:gemini-4-hydrogen:minimal` (CER 5.8%, tol 5.8%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נשבר.
- `gemini:gemini-3.8-flash` (CER 9.6%, tol 0.0%): תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 15.4%, tol 1.9%):  תבדוק את ה-logs של הדיפלוי בשרת NiXOS ותגיד מה נכשר.


## p06-wind-5db (wind 5dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 5.8%, tol 5.8%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נשבר.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל.
- `gemini:gemini-3.8-flash` (CER 9.6%, tol 0.0%): תבדוק את הלוגים של ה-deploy בשרת NixOS ותגיד מה נכשל
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 9.6%, tol 9.6%):  תבדוק את ה-logs של ה-Diploy בשורת MIXOS ותגיד מה נחשב.


## p06-wind-0db (wind 0dB)

Reference: תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל

- `gemini:gemini-4-hydrogen:low` (CER 13.5%, tol 13.5%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד לי מה שבור.
- `gemini:gemini-4-hydrogen:minimal` (CER 19.2%, tol 19.2%): תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד לי את השגיאה.
- `gemini:gemini-3.8-flash` (CER 36.5%, tol 13.5%): תבדוק את הלוגס של הדיפלוי בשרת resources, ותגיד מה נכשל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.5%, tol 36.5%):  תדור את ה-Logs של הדיפלול בשורת KnicksOS ותגיד מנג'ה.


## p07 (clean)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux, ותשמור את הקומיט בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.6%, tol 17.6%):  תעצור את ה-Worker בחלון T-Max ותשמור את הקומית בצד.


## p07-car-10db (car 10dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.6%, tol 17.6%):  תעצור את ה-Worker בחלון T-Max ותשמור את הקומית בצד.


## p07-car-5db (car 5dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux, ותשמור את ה-commit בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.6%, tol 17.6%):  תעצור את ה-Worker בחלון T-Max ותשמור את הקומית בצד.


## p07-car-0db (car 0dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux, ותשמור את ה-commit בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.6%, tol 17.6%):  תעצור את ה-Worker בחלון T-Max ותשמור את הקומית בצד.


## p07-babble-10db (babble 10dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 13.7%, tol 0.0%): תעצור את ה-worker בחלון tmux, ותשמור את הקומיט בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.6%, tol 17.6%):  תעצור את ה-worker בחלון T-Max ותשמור את הקומית בצד.


## p07-babble-5db (babble 5dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 27.5%, tol 27.5%):  תעצור את ה-Worker בחלון סימן ותשמור את הקום התמצא.


## p07-babble-0db (babble 0dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 78.4%, tol 78.4%): תעצור את הדוקר בחלון הקיים תסגור את הפייר וול תשמור את הקונטיינר
- `gemini:gemini-4-hydrogen:minimal` (CER 60.8%, tol 60.8%): תעצור את הבוקר בחלון תסגור את הפיה ושמור את הכסף מתחת מטר
- `gemini:gemini-3.8-flash` (CER 100.0%, tol 100.0%): תפתח אותו כי יש קיר בחלון תזהר, תסגור את ה-PR, ותשמור את הגומי בבקשה, תעשה קומיט.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 62.7%, tol 45.1%):  תעצור את הוורקר בחלונתי, לסגור את הפי-אר ושמור את הרומי בצד.


## p07-wind-10db (wind 10dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux, ותשמור את הקומיט בצד.
- `gemini:gemini-3.8-flash` (CER 27.5%, tol 0.0%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט בצד
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.6%, tol 21.6%):  תעצור את ה-worker בחלון T-Mets ותשמור את הקומית בצד.


## p07-wind-5db (wind 5dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux, ותשמור את ה-commit בצד.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעצור את ה-worker בחלון tmux, ותשמור את ה-commit בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.6%, tol 21.6%):  תעצור את ה-Walker בחלון T-Max ותשמור את הקומית בצד.


## p07-wind-0db (wind 0dB)

Reference: תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד

- `gemini:gemini-4-hydrogen:low` (CER 35.3%, tol 7.8%): תעצור את הוורקר בחלון tmux ותשמור את הקומיט.
- `gemini:gemini-4-hydrogen:minimal` (CER 19.6%, tol 5.9%): תעצור את ה-worker בחלון tmux ותשמור את הקומיט הזה.
- `gemini:gemini-3.8-flash` (CER 43.1%, tol 15.7%): תעצור את הוורקר ב-120 ותשמור את הקומיט בצד.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 47.1%, tol 33.3%):  תעצור את הוורקר בכלל תיליץ ותשמור את הקומית בצעת.


## p08 (clean)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.4%, tol 22.7%):  תריץ ריוויו על הפיער החדש ותבדוק למה עשייה הנפל.


## p08-car-10db (car 10dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.1%, tol 20.5%):  תריץ ריוויו על הפיער החדש ותבדוק למה השיאה הנפל.


## p08-car-5db (car 5dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.1%, tol 20.5%):  תריץ ריוויו על הפיער החדש ותבדוק למה השיאה הנפל.


## p08-car-0db (car 0dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 13.6%, tol 0.0%): תריץ ריוויו על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.4%, tol 22.7%):  תריץ ריוויו על הפיער החדש ותבדוק למה עשייה הנפל.


## p08-babble-10db (babble 10dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.1%, tol 20.5%):  תריץ ריוויו על הפיער החדש ותבדוק למה העשייה נפל.


## p08-babble-5db (babble 5dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 13.6%, tol 13.6%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל. יש לך
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 52.3%, tol 52.3%):  תריץ ריוויוע לפיירה החדש וכתוב למה העשייה הנפל.


## p08-babble-0db (babble 0dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 86.4%, tol 72.7%): תריץ ריוויו על ה-PR הזה. תבדוק למה ה-CI לא עובר. תתקן את הטסטים שנכשלים.
- `gemini:gemini-4-hydrogen:minimal` (CER 29.5%, tol 29.5%): תריץ review על ה-PR, תבדוק למה ה-CI לא עובר.
- `gemini:gemini-3.8-flash` (CER 197.7%, tol 197.7%): C'est écrit view à la fin ? Ah oui, c'est écrit view. C'est écrit doc llama ai à la fin. Tu veux que j'écrive quoi ?
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 68.2%, tol 68.2%):  תריד ריווי על פורט עברי שתבדוק למה עשייה אני לא רואה,


## p08-wind-10db (wind 10dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.4%, tol 22.7%):  תריץ ריוויו על הפיער החדש ותבדוק למה עשייה הנפל.


## p08-wind-5db (wind 5dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.1%, tol 34.1%):  תריץ ריווי על הפייר החדש ותבדוק למה העשייה נפל.


## p08-wind-0db (wind 0dB)

Reference: תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-4-hydrogen:minimal` (CER 4.5%, tol 4.5%): תריץ review על ה-PR החדש, ותבדוק למה ה-CI נכשל.
- `gemini:gemini-3.8-flash` (CER 4.5%, tol 4.5%): צריך review על ה-PR החדש, ותבדוק למה ה-CI נפל.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 54.5%, tol 40.9%):  תריץ ריוויו על הפי ההרחבה ולתדוק למה העשייה היא נחל.


## p09 (clean)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הברנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 30.4%, tol 21.4%):  תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-car-10db (car 10dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 21.4%, tol 12.5%): תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 5.4%, tol 5.4%): תשווה את ה-diff בין שני ה-branch-ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 30.4%, tol 21.4%):  תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-car-5db (car 5dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-4-hydrogen:minimal` (CER 21.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.8-flash` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 30.4%, tol 21.4%):  תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-car-0db (car 0dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 21.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 32.1%, tol 32.1%):  תשווה את עטיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-babble-10db (babble 10dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 32.1%, tol 32.1%):  תשווה את עדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-babble-5db (babble 5dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 37.5%, tol 37.5%):  קשבה את עדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד'


## p09-babble-0db (babble 0dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 39.3%, tol 30.4%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו ממזגים
- `gemini:gemini-4-hydrogen:minimal` (CER 39.3%, tol 30.4%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו ממזגים.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 64.3%, tol 64.3%):  שבא קטיף בבשני הבראנצים לפני שעצי המרצה.


## p09-wind-10db (wind 10dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרג'
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 30.4%, tol 21.4%):  תשווה את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרד''.


## p09-wind-5db (wind 5dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'
- `gemini:gemini-4-hydrogen:minimal` (CER 30.4%, tol 12.5%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו עושים מרג'.
- `gemini:gemini-3.8-flash` (CER 12.5%, tol 12.5%): תשווה את ה-diff בין שני הבראנצ'ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 35.7%, tol 26.8%):  תשבי את הדיף בין שני הברנצ'ים לפני שאנחנו עושים מרצ'


## p09-wind-0db (wind 0dB)

Reference: תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge

- `gemini:gemini-4-hydrogen:low` (CER 39.3%, tol 30.4%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו ממזגים.
- `gemini:gemini-4-hydrogen:minimal` (CER 39.3%, tol 30.4%): תשווה את הדיף בין שני הבראנצ'ים לפני שאנחנו ממזגים.
- `gemini:gemini-3.8-flash` (CER 5.4%, tol 5.4%): תשווה את ה-diff בין שני ה-branch-ים לפני שאנחנו עושים merge.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 57.1%, tol 48.2%):  חשבה את הדיף בין שני הברנצ'ים לפני 1000 סמרד'.


## p10 (clean)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-car-10db (car 10dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-car-5db (car 5dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-car-0db (car 0dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-babble-10db (babble 10dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-babble-5db (babble 5dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS, ותבדוק שהשירות של Houston עולה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 12.5%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של חוסטון עולה.


## p10-babble-0db (babble 0dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 48.2%, tol 48.2%): תעדכן את הפלייס לבדוק שהשירות של קוסט
- `gemini:gemini-4-hydrogen:minimal` (CER 71.4%, tol 71.4%): לבדוק שהשירות של
- `gemini:gemini-3.8-flash` (CER 48.2%, tol 48.2%): תעדכן את ה-file הזה, תוסיף איזה echo, ותבדוק ש-houston עולה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 51.8%, tol 51.8%):  תעדכן את הפלייסל, מיקס אוס ותבדוק שעשקות של רצח.


## p10-wind-10db (wind 10dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 23.2%, tol 0.0%):  תעדכן את הפלייק על NixOS ותבדוק שהשירות של הוסטון עולה.


## p10-wind-5db (wind 5dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-4-hydrogen:minimal` (CER 10.7%, tol 0.0%): תעדכן את הפלייק על NixOS ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תעדכן את ה-flake על NixOS, ותבדוק שהשירות של houston עולה.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.3%, tol 26.8%):  תעדכן את הפלייקה מיקס-או-אס ותבדוק שהשירות של הוסטון עולה.


## p10-wind-0db (wind 0dB)

Reference: תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה

- `gemini:gemini-4-hydrogen:low` (CER 17.9%, tol 17.9%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של Tailscale עובד.
- `gemini:gemini-4-hydrogen:minimal` (CER 14.3%, tol 14.3%): תעדכן את ה-flake על NixOS ותבדוק שהשירות של voxtype עובד.
- `gemini:gemini-3.8-flash` (CER 1.8%, tol 1.8%): תעדכן את ה-flake של NixOS ותבדוק שהשירות של houston עולה
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 39.3%, tol 39.3%):  תעדכן את הפלייקה מיקס אוס ותדוק שהשירות של פיסטון עולה.


## p11 (clean)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה commit קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 28.8%, tol 28.8%):  תפתח WorkTrain a key לתיקון הבג ותעשה קומית קטן וברור.


## p11-car-10db (car 10dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג ותעשה קומיט קטן וברור
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.2%, tol 21.2%):  תפתח worktrein' הכי לתיקון הבג ותעשה קומית קטן וברור.


## p11-car-5db (car 5dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה commit קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.2%, tol 21.2%):  תפתח worktrein' הכי לתיקון הבג ותעשה קומית קטן וברור.


## p11-car-0db (car 0dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.2%, tol 21.2%):  תפתח worktrein' הכי לתיקון הבג ותעשה קומית קטן וברור.


## p11-babble-10db (babble 10dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.0%, tol 25.0%):  תפתח worktrein-haki לתיקון הבג ותעשה קומית קטן וברור.


## p11-babble-5db (babble 5dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.0%, tol 25.0%):  תפתח worktreen-haki לתיקון הבג ותעשה קומית קטן וברוק.


## p11-babble-0db (babble 0dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 80.8%, tol 69.2%): ותעשה קומיט קטן
- `gemini:gemini-4-hydrogen:minimal` (CER 53.8%, tol 42.3%): תפתח worktree ותעשה קומיט קטן
- `gemini:gemini-3.8-flash` (CER 51.9%, tol 40.4%): תסתכל שוב על התיקונים האלה ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 55.8%, tol 55.8%):  נפתח וסגור את תאי, לתריף לבג, בתעשה קומית קטן ובשניסי.


## p11-wind-10db (wind 10dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.2%, tol 21.2%):  תפתח worktrein' הכי לתיקון הבג ותעשה קומית קטן וברור.


## p11-wind-5db (wind 5dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג ותעשה קומיט קטן וברור.
- `gemini:gemini-3.8-flash` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 21.2%, tol 21.2%):  תפתח worktrein' הכי לתיקון הבג ותעשה קומית קטן וברור.


## p11-wind-0db (wind 0dB)

Reference: תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה קומיט קטן וברור.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תפתח worktree נקי לתיקון הבאג, ותעשה commit קטן וברור.
- `gemini:gemini-3.8-flash` (CER 1.9%, tol 1.9%): פתח worktree נקי לתיקון הבאג, ותעשה commit קטן וברור.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.0%, tol 25.0%):  תפתח worktrene-haki לתיקון הבאגו, ותעשה קומית קטן וברוק.


## p12 (clean)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 10.0%, tol 0.0%): תשלח את הלוגים מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 2.0%, tol 2.0%):  תשלח את ה-logs מה-TMX לניתוח ותעשה rebase אם צריך.


## p12-car-10db (car 10dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 2.0%, tol 2.0%):  תשלח את ה-Logs מה-TMX לניתוח ותעשה rebase אם צריך.


## p12-car-5db (car 5dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 2.0%, tol 2.0%):  תשלח את ה-Logs מה-TMX לניתוח ותעשה Rebase אם צריך.


## p12-car-0db (car 0dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 2.0%, tol 2.0%):  תשלח את ה-Logs מה-TMX לניתוח ותעשה rebase אם צריך.


## p12-babble-10db (babble 10dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 10.0%, tol 0.0%): תשלח את הלוגס מה-tmux לניתוח ותעשה rebase אם צריך
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 2.0%, tol 2.0%):  תשלח את ה-Logs מה-TMX לניתוח ותעשה rebase אם צריך.


## p12-babble-5db (babble 5dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 6.0%, tol 6.0%): תשלח את ה-logs מה-tmux לניתוח, ואז תעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 6.0%, tol 6.0%):  תשלח את ה-Logs מה-TMX למותוח ותעשה rebase אם צריך.


## p12-babble-0db (babble 0dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 38.0%, tol 28.0%): תשלח את הלוג של tmux לניתוח ותעשה ריד.
- `gemini:gemini-4-hydrogen:minimal`: error: speech endpoint timed out
- `gemini:gemini-3.8-flash` (CER 80.0%, tol 68.0%): תשלח את ה... לא, מקודם תשלח שוב את ה... תעשה ריבייס, סנכרן את השינויים.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 82.0%, tol 82.0%):  תשלחת הלוא שמרקי דוקסי, שנייה, חסימה את הסרט בו, סרט זרימאר.


## p12-wind-10db (wind 10dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 4.0%, tol 4.0%):  תשלח את ה-Logs מה-TMX למיתוח ותעשה rebase אם צריך.


## p12-wind-5db (wind 5dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 18.0%, tol 18.0%): תשלח את ה-logs מה-tmux למיתוח ותעשה rebase מ-GitHub.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase אם צריך.
- `gemini:gemini-3.8-flash` (CER 10.0%, tol 0.0%): תשלח את הלוגים מה-tmux לניתוח ותעשה rebase אם צריך.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 12.0%, tol 12.0%):  תשלח את ה-Logs מה-TMX לנתוח ותעשה rebase מצרים.


## p12-wind-0db (wind 0dB)

Reference: תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך

- `gemini:gemini-4-hydrogen:low` (CER 14.0%, tol 14.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase לזה.
- `gemini:gemini-4-hydrogen:minimal` (CER 16.0%, tol 16.0%): תשלח את ה-logs מה-tmux לניתוח, ותעשה rebase.
- `gemini:gemini-3.8-flash` (CER 28.0%, tol 18.0%): תשלח לי את הלוגס מה-tmux לניתוח, ותעשה rebase בינתיים.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 30.0%, tol 18.0%):  תשלח את ה-Logs מה-Ti-Nix לניתוח ותעשה ריבייס עם זה.


## p13 (clean)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.0%, tol 3.8%):  תחכה שהCII יסיים לרוץ ואז תעשה merge ודיפלוי אוטומטי.


## p13-car-10db (car 10dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.0%, tol 3.8%):  תחכה שהCIA יסיים לרוץ ואז תעשה merge ודיפלוי אוטומטי.


## p13-car-5db (car 5dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.0%, tol 3.8%):  תחכה שהCII יסיים לרוץ ואז תעשה merge ודיפלוי אוטומטי.


## p13-car-0db (car 0dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 17.0%, tol 3.8%):  תחכה שהCII יסיים לרוץ ואז תעשה merge ודיפלוי אוטומטי.


## p13-babble-10db (babble 10dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 26.4%, tol 3.8%):  תחכה שהCIA יסיים לרוץ ואז תעשה מרג' ודיפלוי אוטומטי.


## p13-babble-5db (babble 5dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 22.6%, tol 22.6%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy ל-production.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 13.2%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy לפרודקשן.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 26.4%, tol 13.2%):  תחכה שהCII יסיים לרוץ, ואז תעשה merge ודיפלוי אותו לשם.


## p13-babble-0db (babble 0dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 45.3%, tol 45.3%): תחכה שה-CI יסיים לרוץ ואז תעשה merge, ואל תשכח לנקות את ה-worktree.
- `gemini:gemini-4-hydrogen:minimal` (CER 60.4%, tol 60.4%): תחכה שה-CI יסיים לרוץ
- `gemini:gemini-3.8-flash` (CER 124.5%, tol 124.5%): כן, כי נהיה לי סיוטים, והסיוטים האלה, שזה עשה לי לא טוב בכלל, ועכשיו אני מרגישה לא טוב עוד יותר.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 84.9%, tol 84.9%):  גדולה: תראה כשעשייה יסיימנו, גדולה: שעשתה, שמרדג, שתוכלויות מועס.


## p13-wind-10db (wind 10dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-4-hydrogen:minimal` (CER 1.9%, tol 1.9%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומט.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 18.9%, tol 5.7%):  תחקה שהCIA יסיים לרוץ ואז תעשה merge ודיפלוי אוטומטי.


## p13-wind-5db (wind 5dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 13.2%, tol 13.2%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy לפרודקשן.
- `gemini:gemini-4-hydrogen:minimal` (CER 13.2%, tol 13.2%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy ל-prod.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 22.6%, tol 9.4%):  תחכה שהCII יסיים לרוץ ואז תעשים merge ודיפלוי אוטומטיק.


## p13-wind-0db (wind 0dB)

Reference: תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי

- `gemini:gemini-4-hydrogen:low` (CER 26.4%, tol 26.4%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ותפרוס.
- `gemini:gemini-4-hydrogen:minimal` (CER 30.2%, tol 30.2%): תחכו שה-CI יסיים לרוץ, ואז תעשו merge ותדפלייו.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תחכה שה-CI יסיים לרוץ, ואז תעשה merge ו-deploy אוטומטי.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 45.3%, tol 45.3%):  בפיקה שהCIA יסיים לרוץ, ואז תעשה מראג' ודיפלול את המראה.


## p14 (clean)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 26.9%, tol 0.0%): תבדוק ביוסטון איזה וורקר תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 3.8%): תבדוק ב-houston איזה וורקר תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 11.5%):  תבדוק ביוסטון איזה וורקר תקוע ותתחלו את ה-TMX.


## p14-car-10db (car 10dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 11.5%, tol 0.0%): תבדוק ב-houston איזה וורקר תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 3.8%): תבדוק ב-houston איזה וורקר תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 15.4%, tol 0.0%): תבדוק ביוסטון איזה worker תקוע, ותאתחל לו את ה-tmux.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 19.2%):  תבדוק ביוסטון איזה ווקר תקוע ותתחלו את ה-TMX.


## p14-car-5db (car 5dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 11.5%, tol 0.0%): תבדוק ב-houston איזה וורקר תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 19.2%):  תבדוק ביוסטון איזה ווקר תקוע ותתחלו את ה-TMX.


## p14-car-0db (car 0dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 34.6%, tol 19.2%):  תבדוק ביוסטון איזה ווקר תקוע ותתחלו את ה-TMX.


## p14-babble-10db (babble 10dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 32.7%, tol 5.8%): תבדוק ביוסטון איזה וורקר תקוע ותאתחל את ה-tmux
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.5%, tol 21.2%):  תבדוק ביוסטון איזה ווקר תקוע ותתחלו את ה-TMS.


## p14-babble-5db (babble 5dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 3.8%, tol 3.8%): תבדוק ב-houston איזה worker תקוע ותאתחלו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 1.9%, tol 1.9%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-TMX.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 51.9%, tol 36.5%):  תמצאו ביוסטון איזה ווקר תקור ותתחלו את התיימת.


## p14-babble-0db (babble 0dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 100.0%, tol 100.0%): 
- `gemini:gemini-4-hydrogen:minimal` (CER 100.0%, tol 100.0%): 
- `gemini:gemini-3.8-flash`: error: speech endpoint timed out
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 55.8%, tol 40.4%):  תבדוק ביוסטון איזה מוקר תקוע ותפתח את זהו את הקייני לתסה.


## p14-wind-10db (wind 10dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 17.3%, tol 9.6%): תבדוק ב-Houston איזה וורקר תקוע ותאתחל את ה-tmux.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 36.5%, tol 13.5%):  תבדוק ביוסטון איזה וורקר תקוע ותתחלו את ה-TMS.


## p14-wind-5db (wind 5dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע ותאתחל לו את ה-tmux.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תבדוק ב-houston איזה worker תקוע, ותאתחל לו את ה-tmux.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 44.2%, tol 28.8%):  תבדוק ביוסטון איזה ווקר תקוע ותתחלו את הטי-אנס.


## p14-wind-0db (wind 0dB)

Reference: תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux

- `gemini:gemini-4-hydrogen:low` (CER 67.3%, tol 67.3%): To set up houston as a worker, follow the commands.
- `gemini:gemini-4-hydrogen:minimal`: error: speech endpoint timed out
- `gemini:gemini-3.8-flash` (CER 86.5%, tol 86.5%): Did you use stone as a weapon to kill off that defendant?
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 88.5%, tol 88.5%):  I could talk to Houston as a worker for four of the fellow continuous.


## p15 (clean)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.9%, tol 25.9%):  תסגור את ה-PR אחרי הרבייו ותמחק את ה-WorkTree MedDisk.


## p15-car-10db (car 10dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 13.0%, tol 0.0%): תסגור את ה-PR אחרי הריוויו ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.9%, tol 25.9%):  תסגור את ה-PR אחרי הרבייו ותמחק את ה-Worktree MedDisk.


## p15-car-5db (car 5dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 24.1%, tol 24.1%):  תסגור את ה-PR אחרי הרבייו ותמחק את ה-Worktree Medisk.


## p15-car-0db (car 0dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 25.9%, tol 25.9%):  תסגור את ה-PR אחרי הרבייו ותמחק את ה-WorkTree MedDisc.


## p15-babble-10db (babble 10dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 13.0%, tol 0.0%): תסגור את ה-PR אחרי הריוויו, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 24.1%, tol 24.1%):  תסגור את ה-PR אחרי הרביוע ותמחק את ה-Worktree Medisk.


## p15-babble-5db (babble 5dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 29.6%, tol 22.2%):  תסגור את הפיאר אחרי הרביעי ותמחק את ה-Worktreמטיסט.


## p15-babble-0db (babble 0dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 77.8%, tol 77.8%): תגיד לי למחוק את הוואטסאפ
- `gemini:gemini-4-hydrogen:minimal` (CER 66.7%, tol 66.7%): תראי לי, ותמחק את ה... שלי
- `gemini:gemini-3.8-flash` (CER 74.1%, tol 74.1%): תזכור איפה יש לך את הרווח, תעשה רווח, ותמחק את הרווח, יש לך מקום ריק
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 90.7%, tol 90.7%):  תסגור את הפייה אבוסריה הרבי, הוא עושה לי הבדוק כמה עצריה, אם נחח את הלוברית,


## p15-wind-10db (wind 10dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 29.6%, tol 29.6%):  תסגור את הפר אחרי הרבייו ותמחק את ה-Worktree Medis.


## p15-wind-5db (wind 5dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-4-hydrogen:minimal` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.8-flash` (CER 0.0%, tol 0.0%): תסגור את ה-PR אחרי ה-review, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 33.3%, tol 25.9%):  תסגור את הפי-אר אחרי הרביעי ותמחק את ה-Worktree Maddies.


## p15-wind-0db (wind 0dB)

Reference: תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק

- `gemini:gemini-4-hydrogen:low` (CER 77.8%, tol 77.8%): He's going to be up for a review, we can park at the worktree next.
- `gemini:gemini-4-hydrogen:minimal` (CER 70.4%, tol 70.4%): Please go to PR for review. We can hack at the worktree next.
- `gemini:gemini-3.8-flash` (CER 22.2%, tol 22.2%): תסגור את ה-PR הרלוונטי, ותמחק את ה-worktree מהדיסק.
- `gemini:gemini-3.5-transcribe`: error: speech endpoint returned HTTP 400: Developer instruction is not enabled for this model
- `openai:Whisper-Large-v3-Turbo` (CER 90.7%, tol 90.7%):  His goal is to be out of their review, but in part of the worktrees matters.


