// Loads the real engine (tester.wasm) for the tests, or null when it has not been
// built. CI builds it first; see web/README.md for the command.
import { existsSync, readFileSync } from 'node:fs'

const at = name => new URL(`../public/${name}`, import.meta.url)

export async function loadEngine() {
  if (!existsSync(at('tester.wasm')) || !existsSync(at('wasm_exec.js'))) return null
  ;(0, eval)(readFileSync(at('wasm_exec.js'), 'utf8'))
  const go = new globalThis.Go()
  const { instance } = await WebAssembly.instantiate(readFileSync(at('tester.wasm')), go.importObject)
  go.run(instance)
  return globalThis
}
