import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const proxyTargets = ['/api', '/aws', '/azure', '/gcp', '/openapi.yaml']

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: Object.fromEntries(
      proxyTargets.map((p) => [
        p,
        { target: 'http://localhost:1704', changeOrigin: true },
      ])
    ),
  },
  build: {
    outDir: 'dist',
    emptyOutDir: false,
  },
})
