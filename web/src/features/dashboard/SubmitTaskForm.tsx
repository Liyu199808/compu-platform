import { useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/Button'
import { Input } from '../../components/Input'
import { useToast } from '../../components/Toast'
import { ApiError } from '../../lib/api'
import {
  createTask,
  isUnauthorizedError,
  toUserMessage,
  validateDurationSec,
  validateGpuCount,
  validateTaskName,
} from '../../lib/tasks'
import type { CreateTaskInput } from '../../lib/tasks'

interface SubmitTaskFormProps {
  /** 最大单节点容量；0 表示暂无节点。 */
  maxGpus: number
  onSubmitted: () => void
}

interface FieldErrors {
  name?: string
  gpu?: string
  duration?: string
}

export function SubmitTaskForm({ maxGpus, onSubmitted }: SubmitTaskFormProps) {
  const { pushToast } = useToast()
  const [name, setName] = useState('')
  const [gpu, setGpu] = useState('1')
  const [duration, setDuration] = useState('')
  const [errors, setErrors] = useState<FieldErrors>({})
  const [submitting, setSubmitting] = useState(false)
  const lockRef = useRef(false)

  const disabled = submitting || maxGpus < 1

  function clearError(field: keyof FieldErrors) {
    setErrors((current) => (current[field] ? { ...current, [field]: undefined } : current))
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (lockRef.current) return

    const nameError = validateTaskName(name)
    const gpuError = validateGpuCount(gpu, maxGpus)
    const durationError = validateDurationSec(duration)
    if (nameError || gpuError || durationError) {
      setErrors({
        name: nameError ?? undefined,
        gpu: gpuError ?? undefined,
        duration: durationError ?? undefined,
      })
      if (nameError) {
        focusField('task-name')
      } else if (gpuError) {
        focusField('task-gpu')
      } else {
        focusField('task-duration')
      }
      return
    }

    lockRef.current = true
    setSubmitting(true)

    const input: CreateTaskInput = { name: name.trim(), gpu_count: Number(gpu.trim()) }
    if (duration.trim()) input.duration_sec = Number(duration.trim())

    try {
      await createTask(input)
      pushToast('任务已提交', 'success')
      setName('')
      setGpu('1')
      setDuration('')
      setErrors({})
      onSubmitted()
    } catch (error) {
      if (isUnauthorizedError(error)) return
      if (error instanceof ApiError) {
        if (error.code === 'INVALID_NAME') {
          setErrors({ name: error.message })
          focusField('task-name')
          return
        }
        if (error.code === 'INVALID_GPU_COUNT') {
          setErrors({ gpu: error.message })
          focusField('task-gpu')
          return
        }
        if (error.code === 'INVALID_DURATION') {
          setErrors({ duration: error.message })
          focusField('task-duration')
          return
        }
      }
      pushToast(toUserMessage(error), 'error')
    } finally {
      lockRef.current = false
      setSubmitting(false)
    }
  }

  return (
    <form className="dash-submit-form" onSubmit={handleSubmit} noValidate>
      <Input
        id="task-name"
        label="任务名称"
        value={name}
        onChange={(event) => {
          setName(event.target.value)
          clearError('name')
        }}
        error={errors.name}
        hint="1–64 个字符"
        placeholder="例如 train-4gpu"
        autoComplete="off"
        disabled={submitting}
      />
      <Input
        id="task-gpu"
        label="GPU 数量"
        type="number"
        min={1}
        max={maxGpus > 0 ? maxGpus : undefined}
        step={1}
        value={gpu}
        onChange={(event) => {
          setGpu(event.target.value)
          clearError('gpu')
        }}
        error={errors.gpu}
        hint={maxGpus > 0 ? `1–${maxGpus}（最大单节点容量）` : '暂无可用节点，无法提交任务'}
        disabled={submitting}
      />
      <Input
        id="task-duration"
        label="运行时长（秒，可选）"
        type="number"
        min={1}
        max={86400}
        step={1}
        value={duration}
        onChange={(event) => {
          setDuration(event.target.value)
          clearError('duration')
        }}
        error={errors.duration}
        hint="留空表示需手动完成"
        placeholder="例如 60"
        disabled={submitting}
      />
      <div className="dash-submit-form__actions">
        <Button type="submit" loading={submitting} disabled={disabled}>
          提交任务
        </Button>
      </div>
    </form>
  )
}

function focusField(id: string) {
  const element = document.getElementById(id)
  if (element instanceof HTMLInputElement) element.focus()
}
