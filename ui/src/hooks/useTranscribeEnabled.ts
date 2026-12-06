import { useEffect, useState } from 'react'
import { fetchTranscribeEnabled } from '../api/transcribe'

/** False until the server reports a transcription endpoint. */
export function useTranscribeEnabled(): boolean {
  const [enabled, setEnabled] = useState(false)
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
