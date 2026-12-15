/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// Vite's CSS pipeline blanks `?raw` css under vitest, so read the files directly.
const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8')
const mocha = read('./mocha.css')
const fleet = read('../fleet/fleet.css')

// Latte is the .light override of the same file: its raw palette replaces Mocha's.
const latteBlock = mocha.slice(mocha.indexOf('.light .mocha {'))
const themes = { mocha, latte: mocha.replace(/\.light \.mocha \{[^}]*\}/, '') + latteBlock.replace('.light .mocha {', '').replace('}', '') }

function declarations(css: string): Map<string, string> {
  const vars = new Map<string, string>()
  for (const m of css.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) vars.set(m[1], m[2].trim())
  return vars
}

function resolve(vars: Map<string, string>, value: string): string {
  const ref = /^var\((--[\w-]+)\)$/.exec(value)
  if (!ref) return value
  const next = vars.get(ref[1])
  if (!next) throw new Error(`unresolved ${ref[1]}`)
  return resolve(vars, next)
}

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

function rule(selector: string): string {
  const i = fleet.indexOf(selector)
  if (i < 0) throw new Error(`no rule ${selector}`)
  return fleet.slice(fleet.indexOf('{', i), fleet.indexOf('}', i))
}

describe('chat bubble flags', () => {
  for (const [name, css] of Object.entries(themes)) {
    for (const selector of ['.chat-optimistic-flag {', '.chat-optimistic-btn {']) {
      it(`${selector.slice(0, -2)} text and border read on the user bubble in ${name} (>= 4.5:1)`, () => {
        const vars = declarations(css)
        const bubble = resolve(vars, 'var(--accent)')
        const body = rule(selector)
        const color = /(?:^|[\s;])color:\s*(var\(--[\w-]+\))/.exec(body)?.[1]
        expect(color).toBeTruthy()
        expect(contrast(resolve(vars, color as string), bubble)).toBeGreaterThanOrEqual(4.5)
        const border = /border(?:-color)?:[^;]*?(var\(--[\w-]+\))/.exec(body)?.[1]
        if (border) expect(contrast(resolve(vars, border), bubble)).toBeGreaterThanOrEqual(4.5)
      })
    }
  }

  it('no flagged state is dimmed', () => {
    const flagged = fleet.slice(fleet.indexOf('.chat-bubble.chat-optimistic.queued,'))
    const body = flagged.slice(flagged.indexOf('{'), flagged.indexOf('}'))
    expect(body).toMatch(/opacity:\s*1\b/)
    for (const m of body.matchAll(/opacity:\s*([\d.]+)/g)) expect(Number(m[1])).toBe(1)
    expect(rule('.chat-optimistic-flag {')).not.toMatch(/opacity/)
  })
})
