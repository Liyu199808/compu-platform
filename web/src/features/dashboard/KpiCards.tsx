import type { Cluster } from '../../lib/tasks'

interface KpiCardsProps {
  cluster: Cluster | null
}

export function KpiCards({ cluster }: KpiCardsProps) {
  const usage =
    cluster && cluster.total_gpus > 0
      ? Math.round((cluster.used_gpus / cluster.total_gpus) * 100)
      : 0

  const items = [
    { label: '总 GPU', value: cluster?.total_gpus, hint: '集群容量', tone: 'neutral' },
    { label: '已用 GPU', value: cluster?.used_gpus, hint: `使用率 ${usage}%`, tone: 'warning' },
    { label: '空闲 GPU', value: cluster?.free_gpus, hint: '可立即调度', tone: 'success' },
    { label: '排队任务', value: cluster?.queued, hint: '等待资源', tone: 'info' },
  ]

  return (
    <div className="dash-kpi-grid">
      {items.map((item) => (
        <div className={`dash-kpi-card dash-kpi-card--${item.tone}`} key={item.label}>
          <span className="dash-kpi-card__label">{item.label}</span>
          <span className="dash-kpi-card__value">{item.value ?? '—'}</span>
          <span className="dash-kpi-card__hint">{item.hint}</span>
        </div>
      ))}
    </div>
  )
}
