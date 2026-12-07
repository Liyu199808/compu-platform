import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useToast } from '../../components/Toast'
import {
  ApiError,
  getMe,
  isAbortError,
  login as apiLogin,
  logout as apiLogout,
  register as apiRegister,
  setUnauthorizedHandler,
  toErrorMessage,
  updateMe as apiUpdateMe,
} from '../../lib/api'
import type { LoginInput, RegisterInput, UpdateProfileInput } from '../../lib/api'
import type { AuthUser } from '../../types'

interface AuthContextValue {
  user: AuthUser | null
  initializing: boolean
  login: (input: LoginInput) => Promise<void>
  register: (input: RegisterInput) => Promise<void>
  logout: () => Promise<void>
  updateProfile: (input: UpdateProfileInput) => Promise<void>
}

const AuthContext = createContext<AuthContextValue | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<AuthUser | null>(null)
  const [initializing, setInitializing] = useState(true)
  const userRef = useRef<AuthUser | null>(null)
  const { pushToast } = useToast()

  useEffect(() => {
    userRef.current = user
  }, [user])

  // 启动时探测会话（DESIGN §8.2）。401 是正常匿名态，不提示。
  useEffect(() => {
    const controller = new AbortController()
    getMe(controller.signal)
      .then((me) => {
        if (!controller.signal.aborted) setUser(me)
      })
      .catch((error: unknown) => {
        if (isAbortError(error) || controller.signal.aborted) return
        if (!(error instanceof ApiError) || error.code !== 'UNAUTHORIZED') {
          pushToast(toErrorMessage(error), 'error')
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setInitializing(false)
      })
    return () => controller.abort()
  }, [pushToast])

  // 任意业务请求返回 401 时回到登录页；已登录才提示“会话过期”。
  useEffect(() => {
    setUnauthorizedHandler(() => {
      if (userRef.current) {
        pushToast('登录已过期，请重新登录', 'error')
      }
      setUser(null)
    })
    return () => setUnauthorizedHandler(null)
  }, [pushToast])

  const login = useCallback(async (input: LoginInput) => {
    setUser(await apiLogin(input))
  }, [])

  const register = useCallback(async (input: RegisterInput) => {
    setUser(await apiRegister(input))
  }, [])

  const logout = useCallback(async () => {
    try {
      await apiLogout()
    } catch {
      // 服务端未确认也要清空本地状态；过期 session 会自然失效。
    } finally {
      setUser(null)
    }
  }, [])

  const updateProfile = useCallback(async (input: UpdateProfileInput) => {
    setUser(await apiUpdateMe(input))
  }, [])

  const value = useMemo(
    () => ({ user, initializing, login, register, logout, updateProfile }),
    [user, initializing, login, register, logout, updateProfile],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext)
  if (!context) {
    throw new Error('useAuth 必须在 AuthProvider 内使用')
  }
  return context
}
