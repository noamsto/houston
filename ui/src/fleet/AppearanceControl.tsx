import { useAppearance, type Appearance } from '../theme/appearance'

const CHOICES: { value: Appearance; label: string }[] = [
  { value: 'system', label: 'System' },
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
]

export function AppearanceControl() {
  const [appearance, setAppearance] = useAppearance()
  return (
    <div className="fleet-appearance" role="group" aria-label="Appearance">
      {CHOICES.map(({ value, label }) => (
        <button
          key={value}
          type="button"
          aria-pressed={appearance === value}
          className={appearance === value ? 'on' : ''}
          onClick={() => setAppearance(value)}
        >
          {label}
        </button>
      ))}
    </div>
  )
}
