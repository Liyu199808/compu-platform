import type { ClusterNode } from './tasks'

/** 不超过该数量时，主页面继续展示全部节点卡片。 */
export const NODE_CARD_THRESHOLD = 8

/** 超过阈值时，主页面最多展示多少个重点节点。 */
export const KEY_NODE_LIMIT = 6

/** 节点使用率；总容量为 0 时视为 0。 */
export function nodeUsageRatio(node: ClusterNode): number {
  if (node.total_gpus <= 0) return 0
  return node.used_gpus / node.total_gpus
}

export interface NodeSummary {
  totalNodes: number
  idle: number
  partial: number
  full: number
  totalGpus: number
  usedGpus: number
}

/** 汇总节点状态：空闲 / 部分占用 / 满载。 */
export function summarizeNodes(nodes: readonly ClusterNode[]): NodeSummary {
  const summary: NodeSummary = {
    totalNodes: nodes.length,
    idle: 0,
    partial: 0,
    full: 0,
    totalGpus: 0,
    usedGpus: 0,
  }

  for (const node of nodes) {
    summary.totalGpus += node.total_gpus
    summary.usedGpus += node.used_gpus
    if (node.total_gpus > 0 && node.free_gpus <= 0) {
      summary.full += 1
    } else if (node.used_gpus > 0) {
      summary.partial += 1
    } else {
      summary.idle += 1
    }
  }
  return summary
}

/**
 * 选择主页面重点节点：使用率高者优先（满载自然排最前），
 * 同使用率按总容量降序，最后按名称升序。
 */
export function selectKeyNodes(
  nodes: readonly ClusterNode[],
  limit = KEY_NODE_LIMIT,
): ClusterNode[] {
  return [...nodes]
    .sort((left, right) => {
      const ratioDiff = nodeUsageRatio(right) - nodeUsageRatio(left)
      if (ratioDiff !== 0) return ratioDiff
      if (right.total_gpus !== left.total_gpus) return right.total_gpus - left.total_gpus
      return left.name.localeCompare(right.name)
    })
    .slice(0, limit)
}

export type NodeSortKey = 'name' | 'total_gpus' | 'used_gpus' | 'free_gpus' | 'running_task_cnt'
export type SortDirection = 'asc' | 'desc'

export interface NodeSort {
  key: NodeSortKey
  direction: SortDirection
}

/** 按列排序；同值按名称升序，保证稳定。 */
export function sortNodes(nodes: readonly ClusterNode[], sort: NodeSort): ClusterNode[] {
  const factor = sort.direction === 'asc' ? 1 : -1
  return [...nodes].sort((left, right) => {
    if (sort.key === 'name') return left.name.localeCompare(right.name) * factor
    const diff = left[sort.key] - right[sort.key]
    if (diff !== 0) return diff * factor
    return left.name.localeCompare(right.name)
  })
}

/** 按名称模糊搜索（大小写不敏感）。 */
export function filterNodesByName(nodes: readonly ClusterNode[], query: string): ClusterNode[] {
  const trimmed = query.trim().toLowerCase()
  if (!trimmed) return [...nodes]
  return nodes.filter((node) => node.name.toLowerCase().includes(trimmed))
}
