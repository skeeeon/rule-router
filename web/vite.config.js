import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  // The templates in the "Add rule" menu are rule-cli's own.
  server: { fs: { allow: ['.', '../cmd/rule-cli/templates'] } },
})
