import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '')
  const apiPort = env.VITE_API_PORT || '8080'
  const devPort = Number(env.VITE_DEV_PORT || 5173)

  return {
    plugins: [react()],
    server: {
      host: 'localhost',
      port: devPort,
      // 端口漂移会让后端的 PUBLIC_ORIGIN 对不上，宁可显式失败。
      strictPort: true,
      proxy: {
        '/api': {
          target: `http://localhost:${apiPort}`,
          changeOrigin: true,
        },
      },
    },
    build: {
      outDir: 'dist',
    },
  }
})
