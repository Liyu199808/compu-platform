import { LoginForm } from './LoginForm'
import { RegisterForm } from './RegisterForm'

export type AuthView = 'login' | 'register'

interface AuthScreenProps {
  view: AuthView
  onChangeView: (view: AuthView) => void
}

export function AuthScreen({ view, onChangeView }: AuthScreenProps) {
  return (
    <div className="auth">
      <section className="auth__card" aria-labelledby="auth-title">
        <header className="auth__header">
          <h1 className="auth__title" id="auth-title">
            CompuPlatform
          </h1>
          <p className="auth__subtitle">GPU 批任务调度平台</p>
        </header>

        <div className="auth__tabs" role="group" aria-label="登录或注册">
          <button
            type="button"
            className="auth__tab"
            aria-pressed={view === 'login'}
            onClick={() => onChangeView('login')}
          >
            登录
          </button>
          <button
            type="button"
            className="auth__tab"
            aria-pressed={view === 'register'}
            onClick={() => onChangeView('register')}
          >
            注册
          </button>
        </div>

        {view === 'login' ? <LoginForm /> : <RegisterForm />}
      </section>
    </div>
  )
}
