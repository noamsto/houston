import { useEffect, useState } from 'react'
import { fetchSpeechEnabled } from '../api/speech'

/** False until the server reports it can narrate. */
export function useSpeechEnabled(): boolean {
  const [enabled, setEnabled] = useState(false)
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
