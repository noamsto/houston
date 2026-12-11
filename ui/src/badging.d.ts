// Badging API and iOS home-screen flag: both are real browser APIs that
// TypeScript's lib.dom does not describe yet. Kept as a strict augmentation
// (no `any`) so a typo or a wrong argument type still fails `tsc`.
export {}

declare global {
  interface Navigator {
    /** Badging API: a count on the installed app's icon. Absent off-install. */
    setAppBadge?(contents?: number): Promise<void>
    /** Badging API: remove the count. Absent off-install. */
    clearAppBadge?(): Promise<void>
    /** iOS standalone mode flag, the Safari-only spelling of display-mode. */
    standalone?: boolean
  }
}
