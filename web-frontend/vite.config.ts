import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const backendOrigin = env.VITE_DEV_BACKEND_ORIGIN || 'http://127.0.0.1:8081'
  return {
    plugins: [react()],
    server: {
      port: 4173,
      proxy: {
        '/api': { target: backendOrigin, changeOrigin: true, ws: true },
      },
    },
    preview: { port: 4173 },
  }
})
