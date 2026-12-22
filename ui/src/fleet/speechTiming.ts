/** Where each spoken word starts inside a clip. The speech model returns audio
 *  only, so words are spread over the voiced time by length and pulled onto the
 *  pauses heard at punctuation. */

export interface ClipPauses {
  duration: number
  /** Stretches of silence, in seconds, oldest first. */
  silences: [number, number][]
}

const FRAME_SECONDS = 0.02
const MIN_PAUSE_FRAMES = 7
const SILENCE_SHARE = 0.08
const MIN_SILENCE_RMS = 100

const chunkId = (view: DataView, at: number) =>
  String.fromCharCode(view.getUint8(at), view.getUint8(at + 1), view.getUint8(at + 2), view.getUint8(at + 3))

/** The pauses of a 16-bit PCM WAV, or null for anything else. */
export function pausesIn(buffer: ArrayBuffer): ClipPauses | null {
  const view = new DataView(buffer)
  if (buffer.byteLength < 12 || chunkId(view, 0) !== 'RIFF' || chunkId(view, 8) !== 'WAVE') return null
  let rate = 0
  let channels = 0
  for (let at = 12; at + 8 <= buffer.byteLength; ) {
    const id = chunkId(view, at)
    const size = view.getUint32(at + 4, true)
    if (id === 'fmt ' && at + 24 <= buffer.byteLength) {
      if (view.getUint16(at + 8, true) !== 1 || view.getUint16(at + 22, true) !== 16) return null
      channels = view.getUint16(at + 10, true)
      rate = view.getUint32(at + 12, true)
    }
    if (id === 'data') {
      if (!rate || !channels) return null
      return scan(view, at + 8, Math.min(size, buffer.byteLength - at - 8), rate, channels)
    }
    at += 8 + size + (size % 2)
  }
  return null
}

function scan(view: DataView, start: number, size: number, rate: number, channels: number): ClipPauses | null {
  const step = channels * 2
  const samples = Math.floor(size / step)
  if (samples === 0) return null
  const frame = Math.max(1, Math.round(rate * FRAME_SECONDS))
  const rms: number[] = []
  for (let from = 0; from < samples; from += frame) {
    const to = Math.min(samples, from + frame)
    let sum = 0
    for (let i = from; i < to; i++) {
      const v = view.getInt16(start + i * step, true)
      sum += v * v
    }
    rms.push(Math.sqrt(sum / (to - from)))
  }
  const loud = [...rms].sort((a, b) => a - b)[Math.floor(rms.length * 0.95)]
  const threshold = Math.max(MIN_SILENCE_RMS, loud * SILENCE_SHARE)
  const duration = samples / rate
  const silences: [number, number][] = []
  let from = -1
  for (let i = 0; i <= rms.length; i++) {
    if (i < rms.length && rms[i] < threshold) {
      if (from < 0) from = i
      continue
    }
    if (from >= 0 && (i - from >= MIN_PAUSE_FRAMES || from === 0 || i === rms.length)) {
      silences.push([(from * frame) / rate, Math.min(duration, (i * frame) / rate)])
    }
    from = -1
  }
  return { duration, silences }
}

/** A word's relative speaking length: Hebrew is written without most vowels and a
 *  digit is read as a whole word or more. */
export function wordWeight(word: string): number {
  let weight = 0
  for (const c of word) {
    if (/\p{N}/u.test(c)) weight += 3
    else if (/\p{Script=Hebrew}/u.test(c)) weight += /\p{L}/u.test(c) ? 1.5 : 0
    else if (/\p{L}/u.test(c)) weight += 1
  }
  return Math.max(weight, 0.5)
}

const pauseWeight = (word: string) => (/[.!?]["')\]]*$/.test(word) ? 6 : /[,;:—–]$/.test(word) ? 3 : 0)

const SNAP_SECONDS = 0.8
const SNAP_SHARE = 0.1

/** The start time of each word of a clip `duration` seconds long. */
export function wordStarts(words: readonly string[], duration: number, silences: readonly [number, number][] = []): number[] {
  const voiced: [number, number][] = []
  let edge = 0
  for (const [from, to] of silences) {
    if (from > edge) voiced.push([edge, Math.min(from, duration)])
    edge = Math.max(edge, to)
  }
  if (edge < duration) voiced.push([edge, duration])
  if (voiced.length === 0) voiced.push([0, duration])

  // Positions of the pauses inside the speech, measured in voiced seconds.
  const gaps: number[] = []
  let total = 0
  for (const [i, [from, to]] of voiced.entries()) {
    total += to - from
    if (i < voiced.length - 1) gaps.push(total)
  }

  // Heard pauses carry the punctuation; without any, the text has to.
  const weights = words.map((w) => wordWeight(w) + (gaps.length === 0 ? pauseWeight(w) : 0))
  const sum = weights.reduce((a, b) => a + b, 0)

  const anchors: [number, number][] = [[0, 0]]
  const tolerance = Math.max(SNAP_SECONDS, total * SNAP_SHARE)
  let next = 0
  let before = 0
  for (let i = 0; i < words.length - 1; i++) {
    before += weights[i]
    if (pauseWeight(words[i]) === 0) continue
    const expected = (before / sum) * total
    let best = -1
    for (let g = next; g < gaps.length; g++) {
      if (Math.abs(gaps[g] - expected) <= tolerance && (best < 0 || Math.abs(gaps[g] - expected) < Math.abs(gaps[best] - expected))) best = g
    }
    if (best < 0) continue
    anchors.push([before, gaps[best]])
    next = best + 1
  }
  anchors.push([sum, total])

  const toTime = (position: number) => {
    let left = position
    for (const [from, to] of voiced) {
      if (left < to - from - 1e-9) return from + left
      left -= to - from
    }
    return duration
  }

  let done = 0
  let a = 0
  return weights.map((w) => {
    while (a < anchors.length - 2 && done >= anchors[a + 1][0] - 1e-9) a++
    const [w0, v0] = anchors[a]
    const [w1, v1] = anchors[a + 1]
    const start = toTime(v0 + ((done - w0) / (w1 - w0 || 1)) * (v1 - v0))
    done += w
    return start
  })
}

/** The index of the word being said at `time`: the last one that has started. */
export function wordAt(starts: readonly number[], time: number): number {
  let low = 0
  let high = starts.length - 1
  while (low < high) {
    const mid = Math.ceil((low + high) / 2)
    if (starts[mid] <= time) low = mid
    else high = mid - 1
  }
  return starts.length === 0 ? -1 : low
}
