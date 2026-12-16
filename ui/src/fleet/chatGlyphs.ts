// Tool-kind and status marks as icon names (`components/icons.tsx`): no text glyph
// draws the same on every platform.
import type { IconName } from '../components/icons'

export const TOOL_KINDS = ['read', 'edit', 'delete', 'move', 'search', 'execute', 'think', 'fetch', 'other'] as const
export type ToolKind = (typeof TOOL_KINDS)[number]

export const KIND_ICON: Record<ToolKind, IconName> = {
  read: 'read',
  edit: 'edit',
  delete: 'delete',
  move: 'move',
  search: 'search',
  execute: 'execute',
  think: 'think',
  fetch: 'fetch',
  other: 'diamond',
}

export function kindIcon(kind: string | undefined): IconName {
  return KIND_ICON[TOOL_KINDS.find((k) => k === kind) ?? 'other']
}

export function statusIcon(status: string | undefined): IconName | undefined {
  if (status === 'completed') return 'check'
  if (status === 'failed') return 'failed'
  if (status === 'pending' || status === 'in_progress') return 'pending'
  return undefined
}
