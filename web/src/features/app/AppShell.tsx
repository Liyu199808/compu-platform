import { Dashboard } from '../dashboard/Dashboard'
import { TopBar } from './TopBar'

export function AppShell() {
  return (
    <div className="app-shell">
      <TopBar />
      <main className="app-main">
        <Dashboard />
      </main>
    </div>
  )
}
