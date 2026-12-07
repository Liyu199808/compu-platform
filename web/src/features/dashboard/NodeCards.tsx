import type { ClusterNode } from '../../lib/tasks'
import { ProgressBar } from './ProgressBar'

interface NodeCardsProps {
  nodes: ClusterNode[]
  isAdmin: boolean
}

export function NodeCards({ nodes, isAdmin }: NodeCardsProps) {
  if (nodes.length === 0) {
    return <p className="dash-empty">暂无节点。</p>
  }

  return (
    <div className="dash-node-grid">
      {nodes.map((node) => {
        const ratio = node.total_gpus > 0 ? node.used_gpus / node.total_gpus : 0
        return (
          <article className="dash-card dash-node-card" key={node.name}>
            <div className="dash-node-card__head">
              <h4 className="dash-node-card__name">{node.name}</h4>
              <span className="dash-muted">{node.free_gpus} 空闲</span>
            </div>
            <ProgressBar
              value={ratio}
              tone={ratio >= 1 ? 'warning' : 'info'}
              label={`${node.name} GPU 使用率`}
              showText
            />
            <p className="dash-node-card__meta">
              已用 {node.used_gpus} / 总量 {node.total_gpus} · 运行中 {node.running_task_cnt} 个任务
            </p>
            {isAdmin && (
              <div className="dash-node-card__tasks">
                {node.running_tasks && node.running_tasks.length > 0 ? (
                  node.running_tasks.map((name) => (
                    <span className="dash-chip" key={name} title={name}>
                      {name}
                    </span>
                  ))
                ) : (
                  <span className="dash-muted">暂无运行中任务</span>
                )}
              </div>
            )}
          </article>
        )
      })}
    </div>
  )
}
