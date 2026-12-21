import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [vue()],
  server: {
    port: 17321,
    strictPort: true
  },
  preview: {
    port: 17322,
    strictPort: true
  }
})
