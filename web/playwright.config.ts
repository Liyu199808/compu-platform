import { defineConfig, devices } from '@playwright/test'
import os from 'node:os'
import path from 'node:path'

const port = 18080
const dbPath = path.join(os.tmpdir(), 'compu-platform-e2e.db')
const nodes = Array.from({ length: 9 }, (_, index) => `node-${String(index + 1).padStart(2, '0')}:4`).join(
  ',',
)

export default defineConfig({
  testDir: './e2e',
  timeout: 60_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: `cd .. && rm -f "${dbPath}" && PORT=${port} DB_PATH="${dbPath}" BCRYPT_COST=4 LOG_FORMAT=text GPU_NODES="${nodes}" go run ./cmd/server`,
    url: `http://127.0.0.1:${port}/api/healthz`,
    reuseExistingServer: false,
    timeout: 120_000,
  },
})
