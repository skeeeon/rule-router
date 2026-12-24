// Builds the rule engine for the browser (public/tester.wasm) with Go's own
// loader for it. `npm run build` runs this first, so the page and the engine are
// always from the same source.
import { execFileSync } from 'node:child_process'
import { copyFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'

const root = join(import.meta.dirname, '..')
const out = join(import.meta.dirname, 'public')

execFileSync('go', ['build', '-ldflags=-s -w', '-o', join(out, 'tester.wasm'), './cmd/wasm'], {
  cwd: root,
  stdio: 'inherit',
  env: { ...process.env, GOOS: 'js', GOARCH: 'wasm' },
})

const goroot = execFileSync('go', ['env', 'GOROOT'], { cwd: root, encoding: 'utf8' }).trim()
rmSync(join(out, 'wasm_exec.js'), { force: true }) // Go's copy can be read-only, and so is ours then
copyFileSync(join(goroot, 'lib/wasm/wasm_exec.js'), join(out, 'wasm_exec.js'))
