/** Tells a voice from a bump or road rumble in one analyser frame, from its spectrum alone.
 *
 *  A neural VAD (Silero, via onnxruntime-web) was weighed and left out: the runtime's wasm plus
 *  the model is several MB for a phone PWA, iOS Safari runs the wasm single-threaded and slow,
 *  and it adds a dependency whose hash the nix build must pin. A spectral check plus a longer minimum speech time catches the reported cases
 *  (bumps, doors, engine and road noise, which sit below the voice band or are flat across it). */

/** The band human speech carries its energy in. */
export const VOICE_LOW_HZ = 300
export const VOICE_HIGH_HZ = 3400
/** The span energy is compared against: below it is rumble and mains hum, above it hiss. */
const TOTAL_LOW_HZ = 60
const TOTAL_HIGH_HZ = 8000
/** At least this share of the energy must sit in the voice band. */
export const MIN_VOICE_SHARE = 0.55
/** Spectral flatness (geometric / arithmetic mean) of the voice band: noise is near 1, voiced speech is peaky. */
export const MAX_FLATNESS = 0.6

/** `db` is one analyser frame in decibels (`getFloatFrequencyData`), `binHz` the width of a bin. */
export function isVoiceFrame(db: Float32Array, binHz: number): boolean {
  let total = 0
  let voice = 0
  let logSum = 0
  let bins = 0
  for (let i = 0; i < db.length; i++) {
    const hz = i * binHz
    if (hz < TOTAL_LOW_HZ || hz > TOTAL_HIGH_HZ) continue
    const power = 10 ** ((Number.isFinite(db[i]) ? db[i] : -140) / 10)
    total += power
    if (hz >= VOICE_LOW_HZ && hz <= VOICE_HIGH_HZ) {
      voice += power
      logSum += Math.log(power + 1e-20)
      bins++
    }
  }
  if (total <= 0 || bins === 0) return false
  if (voice / total < MIN_VOICE_SHARE) return false
  const flatness = Math.exp(logSum / bins) / (voice / bins)
  return flatness <= MAX_FLATNESS
}
