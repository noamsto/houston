import { useEffect, useState } from 'react'

const COARSE = '(pointer: coarse)'

/**
 * True while a message composer's textarea has focus on a touch device, i.e.
 * the on-screen keyboard is (about to be) up. Independent of the viewport
 * gap: the iOS standalone PWA can shrink the layout viewport too, leaving
 * useKeyboardInset at 0 while the keyboard covers the screen.
 *
 * Derived from document.activeElement rather than latched on focus: a
 * focused textarea that is unmounted or disabled may fire no focusout, so the
 * state is re-derived on viewport resize, pointer taps and route changes too.
 */
export function useComposerFocus(): boolean {
  const [focused, setFocused] = useState(false)

  useEffect(() => {
    const coarse = () => Boolean(window.matchMedia?.(COARSE).matches)
    const isComposer = (t: EventTarget | null) =>
      t instanceof HTMLTextAreaElement && t.isConnected && !t.disabled && t.closest('.composer, .mobile-input-bar') !== null
    const sync = () => setFocused(coarse() && isComposer(document.activeElement))
    const onOut = (e: FocusEvent) => {
      // Moving between composer textareas keeps the keyboard up.
      if (!isComposer(e.relatedTarget)) setFocused(false)
    }
    const vv = window.visualViewport
    document.addEventListener('focusin', sync)
    document.addEventListener('focusout', onOut)
    document.addEventListener('pointerdown', sync, true)
    window.addEventListener('hashchange', sync)
    vv?.addEventListener('resize', sync)
    return () => {
      document.removeEventListener('focusin', sync)
      document.removeEventListener('focusout', onOut)
      document.removeEventListener('pointerdown', sync, true)
      window.removeEventListener('hashchange', sync)
      vv?.removeEventListener('resize', sync)
    }
  }, [])

  return focused
}
