import type { ReactNode, SVGProps } from 'react'

// Hand-drawn 24x24 icons. Emoji and Unicode symbols draw differently (or not at all)
// per platform; these follow `currentColor` and look the same everywhere.

const STROKE = {
  attach: <path d="M21 11.5l-8.5 8.5a5 5 0 0 1-7-7l8.5-8.5a3.3 3.3 0 0 1 4.7 4.7l-8.5 8.5a1.7 1.7 0 0 1-2.4-2.4L15 7" />,
  mic: (
    <>
      <rect x="9" y="3" width="6" height="11" rx="3" />
      <path d="M5 11a7 7 0 0 0 14 0M12 18v3" />
    </>
  ),
  speaker: (
    <>
      <path d="M11 5L6 9H3v6h3l5 4z" />
      <path d="M15.5 8.5a5 5 0 0 1 0 7M18.5 5.5a9 9 0 0 1 0 13" />
    </>
  ),
  talk: <path d="M21 12a8 8 0 0 1-11.5 7.2L4 20l1.2-4.5A8 8 0 1 1 21 12z" />,
  car: (
    <>
      <path d="M4 17V13l2-6h12l2 6v4zM4 17v2M20 17v2M4 13h16" />
      <circle cx="8" cy="15" r="0.6" />
      <circle cx="16" cy="15" r="0.6" />
    </>
  ),
  send: <path d="M12 19V5M5 12l7-7 7 7" />,
  sparkle: <path d="M12 3l2 6 6 2-6 2-2 6-2-6-6-2 6-2z" />,
  bolt: <path d="M13 2L4 14h7l-1 8 9-12h-7z" />,
  fork: (
    <>
      <circle cx="6" cy="5" r="2" />
      <circle cx="6" cy="19" r="2" />
      <circle cx="18" cy="9" r="2" />
      <path d="M6 7v10M18 11a4 4 0 0 1-4 4H9a3 3 0 0 0-3 3" />
    </>
  ),
  check: <path d="M5 12l5 5 9-10" />,
  cross: <path d="M6 6l12 12M18 6L6 18" />,
  failed: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M9 9l6 6M15 9l-6 6" />
    </>
  ),
  pending: <circle cx="12" cy="12" r="8" strokeDasharray="3 3" />,
  pause: <path d="M8 5v14M16 5v14" />,
  offline: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M6 6l12 12" />
    </>
  ),
  alert: <path d="M12 5v9M12 18.5v.5" />,
  help: <path d="M9 9a3 3 0 1 1 4 2.8c-.7.4-1 1-1 1.7M12 18.5v.5" />,
  dots: (
    <>
      <circle cx="5" cy="12" r="0.8" />
      <circle cx="12" cy="12" r="0.8" />
      <circle cx="19" cy="12" r="0.8" />
    </>
  ),
  loader: <path d="M12 3a9 9 0 1 0 9 9" />,
  download: <path d="M12 4v11M7 10l5 5 5-5M5 20h14" />,
  checkbox: <rect x="4" y="4" width="16" height="16" rx="3" />,
  'checkbox-on': (
    <>
      <rect x="4" y="4" width="16" height="16" rx="3" />
      <path d="M8 12l3 3 5-6" />
    </>
  ),
  radio: <circle cx="12" cy="12" r="8" />,
  'radio-on': (
    <>
      <circle cx="12" cy="12" r="8" />
      <circle cx="12" cy="12" r="3.5" fill="currentColor" />
    </>
  ),
  diamond: <path d="M12 4l8 8-8 8-8-8z" />,
  read: <path d="M6 3h8l4 4v14H6zM14 3v4h4M9 12h6M9 16h6" />,
  edit: <path d="M4 20l1-4L16 5l3 3L8 19z" />,
  delete: <path d="M5 7h14M9 7V4h6v3M7 7l1 13h8l1-13" />,
  move: <path d="M4 8h14l-3-3M20 16H6l3 3" />,
  search: (
    <>
      <circle cx="11" cy="11" r="6" />
      <path d="M16 16l4 4" />
    </>
  ),
  execute: <path d="M5 7l5 5-5 5M12 18h7" />,
  think: <path d="M12 3a6 6 0 0 0-4 10.5V16h8v-2.5A6 6 0 0 0 12 3zM9.5 19.5h5" />,
  fetch: <path d="M12 4v11M7 10l5 5 5-5M5 20h14" />,
} satisfies Record<string, ReactNode>

const FILLED = {
  dot: <circle cx="12" cy="12" r="5" />,
  up: <path d="M12 7l6 10H6z" />,
  down: <path d="M12 17L6 7h12z" />,
  play: <path d="M8 5l11 7-11 7z" />,
  square: <rect x="6" y="6" width="12" height="12" rx="1.5" />,
} satisfies Record<string, ReactNode>

export type IconName = keyof typeof STROKE | keyof typeof FILLED

export function Icon({ name, size = '1em', ...rest }: { name: IconName; size?: number | string } & Omit<SVGProps<SVGSVGElement>, 'name'>) {
  const isFilled = (n: IconName): n is keyof typeof FILLED => n in FILLED
  const filled = isFilled(name)
  return (
    <svg
      className="icon"
      data-icon={name}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill={filled ? 'currentColor' : 'none'}
      stroke={filled ? 'none' : 'currentColor'}
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...rest}
    >
      {isFilled(name) ? FILLED[name] : STROKE[name]}
    </svg>
  )
}
