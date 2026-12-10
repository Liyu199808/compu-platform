import { describe, expect, it } from 'vitest'
import {
  filterNodesByName,
  nodeUsageRatio,
  selectKeyNodes,
  sortNodes,
  summarizeNodes,
} from './nodes'
import type { ClusterNode } from './tasks'

function node(overrides: Partial<ClusterNode> = {}): ClusterNode {
  return {
    name: 'node-a',
    total_gpus: 4,
    used_gpus: 0,
    free_gpus: 4,
    running_task_cnt: 0,
    ...overrides,
  }
}

describe('node summary', () => {
  it('counts idle, partial and full nodes', () => {
    const summary = summarizeNodes([
      node({ name: 'idle' }),
      node({ name: 'partial', used_gpus: 2, free_gpus: 2, running_task_cnt: 1 }),
      node({ name: 'full', used_gpus: 4, free_gpus: 0, running_task_cnt: 2 }),
    ])
    expect(summary).toEqual({
      totalNodes: 3,
      idle: 1,
      partial: 1,
      full: 1,
      totalGpus: 12,
      usedGpus: 6,
    })
  })

  it('handles zero-capacity nodes without dividing by zero', () => {
    expect(nodeUsageRatio(node({ total_gpus: 0, used_gpus: 0, free_gpus: 0 }))).toBe(0)
  })
})

describe('key nodes', () => {
  it('orders by usage ratio then capacity then name', () => {
    const nodes = [
      node({ name: 'half', used_gpus: 2, free_gpus: 2 }),
      node({ name: 'full', used_gpus: 4, free_gpus: 0 }),
      node({ name: 'idle', used_gpus: 0, free_gpus: 4 }),
    ]
    expect(selectKeyNodes(nodes, 2).map((item) => item.name)).toEqual(['full', 'half'])
  })
})

describe('node sort and search', () => {
  const nodes = [
    node({ name: 'node-b', free_gpus: 1 }),
    node({ name: 'node-a', free_gpus: 4 }),
    node({ name: 'Node-C', free_gpus: 2 }),
  ]

  it('sorts by free gpus ascending/descending', () => {
    expect(sortNodes(nodes, { key: 'free_gpus', direction: 'asc' }).map((n) => n.name)).toEqual([
      'node-b',
      'Node-C',
      'node-a',
    ])
    expect(sortNodes(nodes, { key: 'free_gpus', direction: 'desc' }).map((n) => n.name)).toEqual([
      'node-a',
      'Node-C',
      'node-b',
    ])
  })

  it('filters by name case-insensitively', () => {
    expect(filterNodesByName(nodes, 'NODE-C').map((n) => n.name)).toEqual(['Node-C'])
    expect(filterNodesByName(nodes, 'node-')).toHaveLength(3)
    expect(filterNodesByName(nodes, '  ')).toHaveLength(3)
  })
})
