import { useEffect, useState } from 'react'
import { AppShell } from './features/app/AppShell'
import { AuthScreen } from './features/auth/AuthScreen'
import type { AuthView } from './features/auth/AuthScreen'
import { useAuth } from './features/auth/AuthProvider'

export type View = AuthView | 'app'

export function App() {
  const { user, initializing } = useAuth()
  const [view, setView] = useState<View>('login')

  // 登录 → app；登出/会话失效 → login。匿名时用户切换 tab 不受影响。
  useEffect(() => {
    setView(user ? 'app' : 'login')
  }, [user])

  if (initializing) {
    return (
      <div className="splash" role="status">
        正在加载…
      </div>
    )
  }

  if (user) {
    return <AppShell />
  }

  const authView: AuthView = view === 'register' ? 'register' : 'login'
  return <AuthScreen view={authView} onChangeView={setView} />
}
