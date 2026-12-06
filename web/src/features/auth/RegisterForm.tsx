import { useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/Button'
import { Input } from '../../components/Input'
import { useToast } from '../../components/Toast'
import { ApiError, describeApiError, toErrorMessage } from '../../lib/api'
import type { RegisterInput } from '../../lib/api'
import {
  validateEmail,
  validatePasswordForRegister,
  validateUsernameForRegister,
} from '../../lib/validation'
import { useAuth } from './AuthProvider'

interface RegisterErrors {
  username?: string
  password?: string
  email?: string
  inviteCode?: string
}

const FIELD_BY_CODE: Record<string, keyof RegisterErrors> = {
  INVALID_NAME: 'username',
  USERNAME_TAKEN: 'username',
  INVALID_EMAIL: 'email',
  INVALID_INVITE_CODE: 'inviteCode',
}

const INPUT_ID_BY_FIELD: Record<keyof RegisterErrors, string> = {
  username: 'register-username',
  password: 'register-password',
  email: 'register-email',
  inviteCode: 'register-invite-code',
}

export function RegisterForm() {
  const { register } = useAuth()
  const { pushToast } = useToast()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [email, setEmail] = useState('')
  const [inviteCode, setInviteCode] = useState('')
  const [errors, setErrors] = useState<RegisterErrors>({})
  const [submitting, setSubmitting] = useState(false)
  const submitLock = useRef(false)

  function clearError(field: keyof RegisterErrors) {
    setErrors((prev) => (prev[field] ? { ...prev, [field]: undefined } : prev))
  }

  function focusField(field: keyof RegisterErrors) {
    document.getElementById(INPUT_ID_BY_FIELD[field])?.focus()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (submitLock.current) return

    const nextErrors: RegisterErrors = {
      username: validateUsernameForRegister(username) ?? undefined,
      password: validatePasswordForRegister(password) ?? undefined,
      email: validateEmail(email) ?? undefined,
    }
    setErrors(nextErrors)
    const firstInvalid = (Object.keys(nextErrors) as Array<keyof RegisterErrors>).find(
      (field) => nextErrors[field],
    )
    if (firstInvalid) {
      focusField(firstInvalid)
      return
    }

    const input: RegisterInput = { username: username.trim(), password }
    const trimmedEmail = email.trim()
    if (trimmedEmail) input.email = trimmedEmail
    const trimmedInviteCode = inviteCode.trim()
    if (trimmedInviteCode) input.admin_invite_code = trimmedInviteCode

    submitLock.current = true
    setSubmitting(true)
    try {
      await register(input)
    } catch (error) {
      if (error instanceof ApiError) {
        const field = FIELD_BY_CODE[error.code]
        if (field) {
          setErrors((prev) => ({ ...prev, [field]: error.message }))
          focusField(field)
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
        id="register-username"
        label="用户名"
        name="username"
        autoComplete="username"
        value={username}
        disabled={submitting}
        error={errors.username}
        hint="3–32 个字符，仅限字母、数字和下划线"
        onBlur={() => setErrors((prev) => ({ ...prev, username: validateUsernameForRegister(username) ?? undefined }))}
        onChange={(event) => {
          setUsername(event.target.value)
          clearError('username')
        }}
      />
      <Input
        id="register-password"
        label="密码"
        name="password"
        type="password"
        autoComplete="new-password"
        value={password}
        disabled={submitting}
        error={errors.password}
        hint="8–72 字节"
        onBlur={() => setErrors((prev) => ({ ...prev, password: validatePasswordForRegister(password) ?? undefined }))}
        onChange={(event) => {
          setPassword(event.target.value)
          clearError('password')
        }}
      />
      <Input
        id="register-email"
        label="邮箱（可选）"
        name="email"
        type="email"
        autoComplete="email"
        value={email}
        disabled={submitting}
        error={errors.email}
        onBlur={() => setErrors((prev) => ({ ...prev, email: validateEmail(email) ?? undefined }))}
        onChange={(event) => {
          setEmail(event.target.value)
          clearError('email')
        }}
      />
      <Input
        id="register-invite-code"
        label="管理员邀请码（可选）"
        name="admin_invite_code"
        autoComplete="off"
        value={inviteCode}
        disabled={submitting}
        error={errors.inviteCode}
        onChange={(event) => {
          setInviteCode(event.target.value)
          clearError('inviteCode')
        }}
      />
      <Button type="submit" loading={submitting} className="form__submit">
        注册
      </Button>
    </form>
  )
}
