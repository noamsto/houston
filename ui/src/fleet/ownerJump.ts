export type OwnerJump = 'latest' | 'prev' | 'next'

const SLOP_PX = 4

/** Where to scroll so an owner message sits at the top of the timeline, or null
 *  when nothing lies that way. `tops` are the owner messages' offsets from the
 *  top of the scrollable content, ascending. */
export function ownerJumpTarget(tops: number[], scrollTop: number, jump: OwnerJump): number | null {
  if (tops.length === 0) return null
  if (jump === 'latest') return tops[tops.length - 1]
  if (jump === 'prev') return tops.filter((t) => t < scrollTop - SLOP_PX).pop() ?? null
  return tops.find((t) => t > scrollTop + SLOP_PX) ?? null
}

/** Offsets of the owner's messages from the top of the scroller's content. */
export function ownerMessageTops(scroller: HTMLElement): number[] {
  const base = scroller.getBoundingClientRect().top - scroller.scrollTop
  return Array.from(scroller.querySelectorAll<HTMLElement>('.chat-user')).map((el) => el.getBoundingClientRect().top - base)
}
