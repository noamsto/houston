import { useEffect, useState } from 'react'
import { fetchTranscribeEnabled } from '../api/transcribe'

/** null until the first answer; then whether the server reports a transcription endpoint. */
export function useTranscribeEnabled(): boolean | null {
  const [enabled, setEnabled] = useState<boolean | null>(null)
  useEffect(() => {
    let cancelled = false
    void fetchTranscribeEnabled().then((on) => {
      if (!cancelled) setEnabled(on)
    })
    return () => {
      cancelled = true
    }
  }, [])
  return enabled
}
