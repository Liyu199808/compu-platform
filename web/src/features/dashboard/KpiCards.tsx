import type { Cluster } from '../../lib/tasks'

interface KpiCardsProps {
  cluster: Cluster | null
}

export function KpiCards({ cluster }: KpiCardsProps) {
  const items = [
    { label: '总 GPU', value: cluster?.total_gpus },
    { label: '已用 GPU', value: cluster?.used_gpus },
    { label: '空闲 GPU', value: cluster?.free_gpus },
    { label: '排队任务', value: cluster?.queued },
  ]

  return (
    <div className="dash-kpi-grid">
      {items.map((item) => (
        <div className="dash-kpi-card" key={item.label}>
          <span className="dash-kpi-card__label">{item.label}</span>
          <span className="dash-kpi-card__value">{item.value ?? '—'}</span>
        </div>
      ))}
    </div>
  )
}
