import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Part of the address of tester.wasm and wasm_exec.js, whose names never change.
// Without it a browser goes on using its copy from an earlier build.
process.env.VITE_BUILD = Date.now().toString(36)

export default defineConfig({
  plugins: [vue()],
  // The templates in the "Add rule" menu are rule-cli's own.
  server: { fs: { allow: ['.', '../cmd/rule-cli/templates'] } },
})
