import { reactRouter } from '@react-router/dev/vite'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

const apiURL = process.env.ARK_API_URL || 'http://127.0.0.1:8080'

export default defineConfig({
  plugins: [tailwindcss(), reactRouter()],
  resolve: { tsconfigPaths: true },
  server: {
    port: 5173,
    // In production the reverse proxy does this.
    proxy: {
      '/api': { target: apiURL, xfwd: true },
      '/badge': { target: apiURL, xfwd: true },
    },
  },
})
