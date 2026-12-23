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
          if (id.includes('/node_modules/@primeuix/')) return 'prime-theme'
          if (/\/node_modules\/primevue\/(select|inputnumber|dialog|confirmdialog|button|toggleswitch|toast)\//.test(id)) return 'prime-controls'
        },
      },
    },
  },
  server: { proxy: { '/api': 'http://127.0.0.1:8090' } },
})
