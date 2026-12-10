import { useSyncExternalStore } from 'react'
import { subscribeSuperAgentName, superAgentName } from '../api/mode'

export function useSuperName(): string {
  return useSyncExternalStore(subscribeSuperAgentName, superAgentName)
}
