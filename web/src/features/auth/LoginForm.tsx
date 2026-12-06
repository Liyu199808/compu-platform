import { useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/Button'
import { Input } from '../../components/Input'
import { useToast } from '../../components/Toast'
import { ApiError, describeApiError, toErrorMessage } from '../../lib/api'
import { validateRequired } from '../../lib/validation'
import { useAuth } from './AuthProvider'

interface LoginErrors {
  username?: string
  password?: string
}

export function LoginForm() {
  const { login } = useAuth()
  const { pushToast } = useToast()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [errors, setErrors] = useState<LoginErrors>({})
  const [submitting, setSubmitting] = useState(false)
  const submitLock = useRef(false)

  function clearError(field: keyof LoginErrors) {
    setErrors((prev) => (prev[field] ? { ...prev, [field]: undefined } : prev))
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (submitLock.current) return

    const nextErrors: LoginErrors = {
      username: validateRequired(username, '请输入用户名') ?? undefined,
      password: validateRequired(password, '请输入密码') ?? undefined,
    }
    setErrors(nextErrors)
    if (nextErrors.username) {
      document.getElementById('login-username')?.focus()
      return
    }
    if (nextErrors.password) {
      document.getElementById('login-password')?.focus()
      return
    }

    submitLock.current = true
    setSubmitting(true)
    try {
      await login({ username: username.trim(), password })
    } catch (error) {
      if (error instanceof ApiError) {
        if (error.code === 'INVALID_CREDENTIALS') {
          setErrors({ password: error.message })
          document.getElementById('login-password')?.focus()
          return
        }
        pushToast(describeApiError(error), 'error')
      } else {
        pushToast(toErrorMessage(error), 'error')
      }
    } finally {
      submitLock.current = false
      setSubmitting(false)
    }
  }

  return (
    <form className="form" onSubmit={handleSubmit} noValidate>
      <Input
        id="login-username"
        label="用户名"
        name="username"
        autoComplete="username"
        value={username}
        disabled={submitting}
        error={errors.username}
        onChange={(event) => {
          setUsername(event.target.value)
          clearError('username')
        }}
      />
      <Input
        id="login-password"
        label="密码"
        name="password"
        type="password"
        autoComplete="current-password"
        value={password}
        disabled={submitting}
        error={errors.password}
        onChange={(event) => {
          setPassword(event.target.value)
          clearError('password')
        }}
      />
      <Button type="submit" loading={submitting} className="form__submit">
        登录
      </Button>
    </form>
  )
}
