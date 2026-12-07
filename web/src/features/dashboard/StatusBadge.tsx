import { Badge } from '../../components/Badge'
import { statusLabel, statusTone } from '../../lib/tasks'
import type { TaskStatus } from '../../lib/tasks'

export function StatusBadge({ status }: { status: TaskStatus }) {
  return <Badge tone={statusTone(status)}>{statusLabel(status)}</Badge>
}
