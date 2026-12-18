import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  base: './',
  plugins: [vue(), tailwindcss()],
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (/node_modules\/(primevue|@primevue|@primeuix)\//.test(id)) return 'primevue'
        },
      },
    },
  },
  server: { proxy: { '/api': 'http://127.0.0.1:8090' } },
})
