import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      // Keep the original Host header: the API compares it with Origin.
      '/api': { target: 'http://127.0.0.1:8080', changeOrigin: false },
    },
  },
})
