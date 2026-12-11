import { useEffect, useState } from 'react'
import { fetchSpeechEnabled } from '../api/speech'

/** The server's narration capability, or null until it answers: a server that
 *  can narrate must not be called unavailable during that round trip. */
export function useSpeechEnabled(): boolean | null {
  const [enabled, setEnabled] = useState<boolean | null>(null)
  useEffect(() => {
    let cancelled = false
    void fetchSpeechEnabled().then((on) => {
      if (!cancelled) setEnabled(on)
    })
    return () => {
      cancelled = true
    }
  }, [])
  return enabled
}
