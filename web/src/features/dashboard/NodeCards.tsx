import { useMemo, useState } from 'react'
import { Button } from '../../components/Button'
import type { ClusterNode } from '../../lib/tasks'
import {
  KEY_NODE_LIMIT,
  NODE_CARD_THRESHOLD,
  nodeUsageRatio,
  selectKeyNodes,
  summarizeNodes,
} from '../../lib/nodes'
import { NodeTableDialog } from './NodeTableDialog'
import { ProgressBar } from './ProgressBar'

interface NodeCardsProps {
  nodes: ClusterNode[]
  isAdmin: boolean
}

function NodeCard({
  node,
  isAdmin,
  showTasks,
}: {
  node: ClusterNode
  isAdmin: boolean
  showTasks: boolean
}) {
  const ratio = nodeUsageRatio(node)
  return (
    <article className="dash-card dash-node-card">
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
      {isAdmin && showTasks && (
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
}

export function NodeCards({ nodes, isAdmin }: NodeCardsProps) {
  const [allOpen, setAllOpen] = useState(false)

  const large = nodes.length > NODE_CARD_THRESHOLD
  const summary = useMemo(() => summarizeNodes(nodes), [nodes])
  const visibleNodes = useMemo(
    () => (large ? selectKeyNodes(nodes) : nodes),
    [large, nodes],
  )

  if (nodes.length === 0) {
    return <p className="dash-empty">暂无节点。</p>
  }

  return (
    <div className="dash-node-section">
      {large && (
        <div className="dash-node-overview">
          <span>
            共 <strong>{summary.totalNodes}</strong> 个节点
          </span>
          <span className="dash-node-overview__idle">空闲 {summary.idle}</span>
          <span className="dash-node-overview__partial">部分占用 {summary.partial}</span>
          <span className="dash-node-overview__full">满载 {summary.full}</span>
          <span className="dash-muted">
            GPU 已用 {summary.usedGpus} / {summary.totalGpus}
          </span>
        </div>
      )}

      <div className="dash-node-grid">
        {visibleNodes.map((node) => (
          <NodeCard
            key={node.name}
            node={node}
            isAdmin={isAdmin}
            showTasks={!large}
          />
        ))}
      </div>

      {large && (
        <div className="dash-node-actions">
          <Button variant="secondary" onClick={() => setAllOpen(true)}>
            查看全部 {nodes.length} 个节点
          </Button>
          <span className="dash-muted">
            主页面展示 {Math.min(KEY_NODE_LIMIT, nodes.length)} 个重点节点
          </span>
        </div>
      )}

      <NodeTableDialog
        open={allOpen}
        nodes={nodes}
        isAdmin={isAdmin}
        onClose={() => setAllOpen(false)}
      />
    </div>
  )
}
