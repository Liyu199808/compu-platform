import type { StatusTone } from '../../lib/tasks'

interface ProgressBarProps {
  /** 0..1；null 表示该项没有进度。 */
  value: number | null
  tone?: StatusTone
  label?: string
  showText?: boolean
}

export function ProgressBar({
  value,
  tone = 'info',
  label = '进度',
  showText = false,
}: ProgressBarProps) {
  if (value === null) return <span className="dash-muted">—</span>

  const percent = Math.round(Math.min(1, Math.max(0, value)) * 100)

  return (
    <div className="dash-progress-wrap">
      <div
        className="dash-progress"
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`${percent}%`}
      >
        <div
          className={`dash-progress__fill dash-progress__fill--${tone}`}
          style={{ width: `${percent}%` }}
        />
      </div>
      {showText && <span className="dash-progress__text">{percent}%</span>}
    </div>
  )
}
