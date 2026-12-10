import { describe, expect, it } from 'vitest'
import {
  countForFilter,
  filterTasks,
  filterTasksBySearch,
  formatDuration,
  isHistoryFilter,
  newIdempotencyKey,
  queuePositionText,
  sortTasksBy,
  taskProgress,
  validateDurationSec,
  validateGpuCount,
  validateTaskName,
} from './tasks'
import type { Task, TaskCounts } from './tasks'

function task(overrides: Partial<Task> = {}): Task {
  return {
    id: 't1',
    owner_id: 'u1',
    owner_username: 'alice',
    name: 'job',
    gpu_count: 1,
    status: 'RUNNING',
    node_name: null,
    duration_sec: null,
    created_at: '2026-12-10T10:00:00Z',
    started_at: '2026-12-10T10:00:00Z',
    finished_at: null,
    fail_reason: null,
    ...overrides,
  }
}

describe('filterTasks', () => {
  const tasks = [
    task({ id: 'q', status: 'QUEUED' }),
    task({ id: 'r', status: 'RUNNING' }),
    task({ id: 'c', status: 'COMPLETED' }),
    task({ id: 'x', status: 'CANCELED' }),
  ]

  it('filters active and single statuses', () => {
    expect(filterTasks(tasks, 'ACTIVE').map((item) => item.id)).toEqual(['q', 'r'])
    expect(filterTasks(tasks, 'QUEUED').map((item) => item.id)).toEqual(['q'])
    expect(filterTasks(tasks, 'ALL')).toHaveLength(4)
  })
})

describe('sortTasksBy', () => {
  const tasks = [
    task({ id: 'b', gpu_count: 2, node_name: 'node-b', created_at: '2026-12-10T10:02:00Z' }),
    task({ id: 'a', gpu_count: 4, node_name: null, created_at: '2026-12-10T10:01:00Z' }),
    task({ id: 'c', gpu_count: 1, node_name: 'node-a', created_at: '2026-12-10T10:03:00Z' }),
  ]

  it('sorts by gpu and node', () => {
    expect(
      sortTasksBy(tasks, { key: 'gpu_count', direction: 'desc' }).map((item) => item.id),
    ).toEqual(['a', 'b', 'c'])
    expect(
      sortTasksBy(tasks, { key: 'node_name', direction: 'asc' }).map((item) => item.id),
    ).toEqual(['a', 'c', 'b'])
  })

  it('sorts by created_at both directions', () => {
    expect(
      sortTasksBy(tasks, { key: 'created_at', direction: 'asc' }).map((item) => item.id),
    ).toEqual(['a', 'b', 'c'])
    expect(
      sortTasksBy(tasks, { key: 'created_at', direction: 'desc' }).map((item) => item.id),
    ).toEqual(['c', 'b', 'a'])
  })
})

describe('search and tab helpers', () => {
  const tasks = [
    task({ name: 'Train-Alpha', owner_username: 'Alice' }),
    task({ name: 'eval', owner_username: 'bob' }),
  ]

  it('matches task name case-insensitively', () => {
    expect(filterTasksBySearch(tasks, 'train')).toHaveLength(1)
    expect(filterTasksBySearch(tasks, '  ')).toHaveLength(2)
  })

  it('matches owner only when enabled', () => {
    expect(filterTasksBySearch(tasks, 'bob')).toHaveLength(0)
    expect(filterTasksBySearch(tasks, 'bob', true)).toHaveLength(1)
  })

  it('identifies history filters and counts', () => {
    const counts: TaskCounts = {
      queued: 2,
      running: 3,
      completed: 4,
      canceled: 5,
      total: 14,
    }
    expect(isHistoryFilter('ALL')).toBe(true)
    expect(isHistoryFilter('ACTIVE')).toBe(false)
    expect(countForFilter(counts, 'ACTIVE')).toBe(5)
    expect(countForFilter(counts, 'CANCELED')).toBe(5)
    expect(countForFilter(counts, 'ALL')).toBe(14)
  })
})

describe('task progress and queue text', () => {
  it('computes progress for each status', () => {
    const now = Date.parse('2026-12-10T10:00:30Z')
    expect(taskProgress(task({ status: 'QUEUED', duration_sec: 60 }), now)).toBe(0)
    expect(taskProgress(task({ status: 'COMPLETED', duration_sec: 60 }), now)).toBe(1)
    expect(taskProgress(task({ status: 'RUNNING', duration_sec: 60 }), now)).toBe(0.5)
    expect(
      taskProgress(
        task({
          status: 'CANCELED',
          duration_sec: 60,
          finished_at: '2026-12-10T10:00:15Z',
        }),
        now,
      ),
    ).toBe(0.25)
    expect(taskProgress(task({ duration_sec: null }), now)).toBeNull()
  })

  it('formats queue position only for queued tasks', () => {
    expect(queuePositionText(task({ status: 'QUEUED', queue_position: 3 }))).toBe('第 3 位')
    expect(queuePositionText(task({ status: 'RUNNING', queue_position: 3 }))).toBeNull()
    expect(queuePositionText(task({ status: 'QUEUED' }))).toBeNull()
  })
})

describe('validation and formatting', () => {
  it('validates task fields', () => {
    expect(validateTaskName('   ')).not.toBeNull()
    expect(validateTaskName('a'.repeat(65))).not.toBeNull()
    expect(validateTaskName('train')).toBeNull()
    expect(validateGpuCount('0', 4)).not.toBeNull()
    expect(validateGpuCount('abc', 4)).not.toBeNull()
    expect(validateGpuCount('5', 4)).not.toBeNull()
    expect(validateGpuCount('4', 4)).toBeNull()
    expect(validateDurationSec('0')).not.toBeNull()
    expect(validateDurationSec('86401')).not.toBeNull()
    expect(validateDurationSec('')).toBeNull()
    expect(validateDurationSec('60')).toBeNull()
  })

  it('formats durations', () => {
    expect(formatDuration(3661)).toBe('1 小时 01 分')
    expect(formatDuration(61)).toBe('1 分 01 秒')
    expect(formatDuration(5)).toBe('5 秒')
    expect(formatDuration(null)).toBe('—')
  })

  it('generates distinct idempotency keys', () => {
    const first = newIdempotencyKey()
    const second = newIdempotencyKey()
    expect(first).not.toBe(second)
    expect(first.length).toBeGreaterThan(8)
    expect(first).toMatch(/^[A-Za-z0-9._~-]+$/)
  })
})
