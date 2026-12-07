import type { AdminUser, AuthUser } from '../types'

interface ApiErrorEnvelope {
  error?: {
    code?: unknown
    message?: unknown
  }
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly retryAfterSec?: number

  constructor(status: number, code: string, message: string, retryAfterSec?: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.retryAfterSec = retryAfterSec
  }
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'DELETE'
  body?: unknown
  signal?: AbortSignal
  /** 额外请求头（例如提交任务的 Idempotency-Key）。 */
  headers?: Record<string, string>
  /** 登录、注册、启动探测等请求不应触发全局“会话过期”回调。 */
  skipAuthHandler?: boolean
}

export type UnauthorizedHandler = (error: ApiError) => void

let unauthorizedHandler: UnauthorizedHandler | null = null

/** 由 AuthProvider 注册；api.ts 不 import 任何 React 代码，避免循环依赖。 */
export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler
}

export function isAbortError(error: unknown): boolean {
  return (
    typeof error === 'object' &&
    error !== null &&
    'name' in error &&
    (error as { name?: unknown }).name === 'AbortError'
  )
}

export function toErrorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return '发生未知错误'
}

/** 429 时优先展示后端 Retry-After 的秒数。 */
export function describeApiError(error: ApiError): string {
  if (error.code === 'RATE_LIMITED' && error.retryAfterSec !== undefined) {
    return `请求过于频繁，请 ${error.retryAfterSec} 秒后再试`
  }
  return error.message
}

export async function request<T>(
  path: `/api/${string}`,
  options: RequestOptions = {},
): Promise<T> {
  const { method = 'GET', body, signal, headers: extraHeaders, skipAuthHandler = false } = options
  const headers = new Headers({ Accept: 'application/json' })
  if (body !== undefined) {
    headers.set('Content-Type', 'application/json')
  }
  for (const [name, value] of Object.entries(extraHeaders ?? {})) {
    headers.set(name, value)
  }

  let response: Response
  try {
    response = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'include',
      cache: 'no-store',
      signal,
    })
  } catch (error) {
    if (isAbortError(error)) throw error
    throw new ApiError(0, 'NETWORK', '无法连接服务器，请确认后端已启动')
  }

  const retryAfterSec = parseRetryAfter(response.headers.get('Retry-After'))

  if (response.status === 204) {
    return undefined as T
  }

  const text = await response.text()
  let payload: unknown = null
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = null
    }
  }

  if (!response.ok) {
    const error = buildApiError(response.status, payload, retryAfterSec)
    if (response.status === 401 && !skipAuthHandler) {
      unauthorizedHandler?.(error)
    }
    throw error
  }

  if (text && payload === null) {
    throw new ApiError(response.status, 'INVALID_RESPONSE', '服务器返回了无法解析的数据')
  }

  return payload as T
}

function buildApiError(status: number, payload: unknown, retryAfterSec?: number): ApiError {
  let code = `HTTP_${status}`
  let message = statusMessage(status)

  if (typeof payload === 'object' && payload !== null) {
    const envelope = payload as ApiErrorEnvelope
    if (typeof envelope.error?.code === 'string') code = envelope.error.code
    if (typeof envelope.error?.message === 'string') message = envelope.error.message
  }

  return new ApiError(status, code, message, retryAfterSec)
}

function statusMessage(status: number): string {
  switch (status) {
    case 400:
      return '请求参数有误'
    case 401:
      return '登录状态已失效，请重新登录'
    case 403:
      return '没有权限或请求来源不被允许'
    case 404:
      return '请求的资源不存在'
    case 409:
      return '资源冲突'
    case 429:
      return '请求过于频繁，请稍后再试'
    case 500:
      return '服务器内部错误'
    default:
      return `请求失败（HTTP ${status}）`
  }
}

function parseRetryAfter(value: string | null): number | undefined {
  if (!value) return undefined
  const seconds = Number(value)
  return Number.isFinite(seconds) && seconds >= 0 ? Math.ceil(seconds) : undefined
}

// ---------- 认证接口（DESIGN §7.1） ----------

export interface LoginInput {
  username: string
  password: string
}

export interface RegisterInput {
  username: string
  password: string
  email?: string
  admin_invite_code?: string
}

export function getMe(signal?: AbortSignal): Promise<AuthUser> {
  // 启动探测的 401 是正常匿名态，不应触发全局登出提示。
  return request<AuthUser>('/api/auth/me', { skipAuthHandler: true, signal })
}

export async function login(input: LoginInput): Promise<AuthUser> {
  await request<void>('/api/auth/login', {
    method: 'POST',
    body: input,
    skipAuthHandler: true,
  })
  return getMe()
}

export async function register(input: RegisterInput): Promise<AuthUser> {
  await request<void>('/api/auth/register', {
    method: 'POST',
    body: input,
    skipAuthHandler: true,
  })
  return getMe()
}

export function logout(): Promise<void> {
  // 空对象确保带上 Content-Type: application/json，满足 CSRFGuard。
  return request<void>('/api/auth/logout', { method: 'POST', body: {} })
}

export interface UpdateProfileInput {
  email?: string | null
  email_notify?: boolean
}

export function updateMe(input: UpdateProfileInput): Promise<AuthUser> {
  return request<AuthUser>('/api/auth/me', { method: 'PATCH', body: input })
}

/** 管理员只读用户目录；普通用户会收到 403。 */
export function listUsers(signal?: AbortSignal): Promise<AdminUser[]> {
  return request<{ users: AdminUser[] }>('/api/users', { signal }).then(
    (body) => body.users ?? [],
  )
}
