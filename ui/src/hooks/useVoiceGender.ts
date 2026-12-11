import { useEffect, useState } from 'react'
import { fetchVoiceGender } from '../api/speech'
import type { VoiceGender } from '../fleet/voiceTalk'

/** The narrator voice's grammatical gender; null until the server answers, and
 *  when it knows none. */
export function useVoiceGender(): VoiceGender | null {
  const [gender, setGender] = useState<VoiceGender | null>(null)
  useEffect(() => {
    let cancelled = false
    void fetchVoiceGender().then((g) => {
      if (!cancelled) setGender(g)
    })
    return () => {
      cancelled = true
    }
  }, [])
  return gender
}
