import { useMemo, useState } from 'react'
import { Button } from '../../components/Button'
import { Dialog } from '../../components/Dialog'
import { Input } from '../../components/Input'
import { filterNodesByName, sortNodes } from '../../lib/nodes'
import type { NodeSort, NodeSortKey } from '../../lib/nodes'
import type { ClusterNode } from '../../lib/tasks'

const PAGE_SIZE = 20

interface NodeTableDialogProps {
  open: boolean
  nodes: ClusterNode[]
  isAdmin: boolean
  onClose: () => void
}

interface SortHeaderProps {
  label: string
  sortKey: NodeSortKey
  sort: NodeSort
  onSort: (key: NodeSortKey) => void
}

function SortHeader({ label, sortKey, sort, onSort }: SortHeaderProps) {
  const active = sort.key === sortKey
  const ariaSort = active ? (sort.direction === 'asc' ? 'ascending' : 'descending') : 'none'
  return (
    <th scope="col" aria-sort={ariaSort}>
      <button
        type="button"
        className={active ? 'node-table__sort node-table__sort--active' : 'node-table__sort'}
        onClick={() => onSort(sortKey)}
      >
        {label}
        <span aria-hidden="true">{active ? (sort.direction === 'asc' ? ' ↑' : ' ↓') : ''}</span>
      </button>
    </th>
  )
}

/** 全部节点弹窗：搜索、排序、分页；管理员额外看到运行中任务名。 */
export function NodeTableDialog({ open, nodes, isAdmin, onClose }: NodeTableDialogProps) {
  const [query, setQuery] = useState('')
  const [sort, setSort] = useState<NodeSort>({ key: 'name', direction: 'asc' })
  const [page, setPage] = useState(1)

  const filtered = useMemo(() => filterNodesByName(nodes, query), [nodes, query])
  const sorted = useMemo(() => sortNodes(filtered, sort), [filtered, sort])
  const totalPages = Math.max(1, Math.ceil(sorted.length / PAGE_SIZE))
  const currentPage = Math.min(page, totalPages)
  const visible = sorted.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE)

  function handleSort(key: NodeSortKey) {
    setSort((current) => {
      if (current.key === key) {
        return { key, direction: current.direction === 'asc' ? 'desc' : 'asc' }
      }
      return { key, direction: key === 'name' ? 'asc' : 'desc' }
    })
    setPage(1)
  }

  return (
    <Dialog open={open} title={`全部节点（${nodes.length}）`} onClose={onClose}>
      <div className="node-table-toolbar">
        <Input
          id="node-search"
          label="搜索节点"
          value={query}
          onChange={(event) => {
            setQuery(event.target.value)
            setPage(1)
          }}
          placeholder="按节点名搜索"
          autoComplete="off"
        />
        <span className="dash-muted">
          {query ? `匹配 ${sorted.length} / 共 ${nodes.length} 个` : `共 ${sorted.length} 个节点`}
        </span>
      </div>

      {sorted.length === 0 ? (
        <p className="node-table-empty">没有匹配的节点。</p>
      ) : (
        <>
          <div className="node-table-wrap">
            <table className="node-table">
              <caption className="dash-visually-hidden">全部节点使用情况</caption>
              <thead>
                <tr>
                  <SortHeader label="节点" sortKey="name" sort={sort} onSort={handleSort} />
                  <SortHeader label="总量" sortKey="total_gpus" sort={sort} onSort={handleSort} />
                  <SortHeader label="已用" sortKey="used_gpus" sort={sort} onSort={handleSort} />
                  <SortHeader label="空闲" sortKey="free_gpus" sort={sort} onSort={handleSort} />
                  <SortHeader
                    label="运行中"
                    sortKey="running_task_cnt"
                    sort={sort}
                    onSort={handleSort}
                  />
                  {isAdmin && <th scope="col">运行任务</th>}
                </tr>
              </thead>
              <tbody>
                {visible.map((node) => (
                  <tr key={node.name}>
                    <td className="node-table__name">{node.name}</td>
                    <td>{node.total_gpus}</td>
                    <td>{node.used_gpus}</td>
                    <td>{node.free_gpus}</td>
                    <td>{node.running_task_cnt}</td>
                    {isAdmin && (
                      <td>
                        <div className="node-table__tasks">
                          {node.running_tasks && node.running_tasks.length > 0 ? (
                            node.running_tasks.map((name) => (
                              <span className="dash-chip" key={name} title={name}>
                                {name}
                              </span>
                            ))
                          ) : (
                            <span className="dash-muted">—</span>
                          )}
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="node-pagination">
            <span className="dash-muted">
              第 {currentPage} / {totalPages} 页
            </span>
            <div className="node-pagination__actions">
              <Button
                variant="secondary"
                onClick={() => setPage((value) => Math.max(1, value - 1))}
                disabled={currentPage <= 1}
              >
                上一页
              </Button>
              <Button
                variant="secondary"
                onClick={() => setPage((value) => Math.min(totalPages, value + 1))}
                disabled={currentPage >= totalPages}
              >
                下一页
              </Button>
            </div>
          </div>
        </>
      )}
    </Dialog>
  )
}
