import { useEffect, useState } from 'react'

const COARSE = '(pointer: coarse)'

/**
 * True while a message composer's textarea has focus on a touch device, i.e.
 * the on-screen keyboard is (about to be) up. Independent of the viewport
 * gap: the iOS standalone PWA can shrink the layout viewport too, leaving
 * useKeyboardInset at 0 while the keyboard covers the screen.
 */
export function useComposerFocus(): boolean {
  const [focused, setFocused] = useState(false)

  useEffect(() => {
    const coarse = () => Boolean(window.matchMedia?.(COARSE).matches)
    const isComposer = (t: EventTarget | null) =>
      t instanceof HTMLTextAreaElement && t.closest('.composer, .mobile-input-bar') !== null
    const onIn = (e: FocusEvent) => {
      if (isComposer(e.target) && coarse()) setFocused(true)
    }
    const onOut = (e: FocusEvent) => {
      // Moving between composer textareas keeps the keyboard up.
      if (isComposer(e.target) && !isComposer(e.relatedTarget)) setFocused(false)
    }
    document.addEventListener('focusin', onIn)
    document.addEventListener('focusout', onOut)
    return () => {
      document.removeEventListener('focusin', onIn)
      document.removeEventListener('focusout', onOut)
    }
  }, [])

  return focused
}
