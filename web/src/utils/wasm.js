// WASM loader for the Go rule evaluation engine.
// Lazy-loads tester.wasm on first use and exposes evaluateRule() and
// validateRules().

let wasmReady = false
let wasmLoading = false
let wasmError = null
let loadPromise = null

export function getWasmState() {
  return { ready: wasmReady, loading: wasmLoading, error: wasmError }
}

export async function loadWasm() {
  if (wasmReady) return
  if (loadPromise) return loadPromise

  wasmLoading = true
  wasmError = null

  loadPromise = (async () => {
    try {
      const go = new globalThis.Go()
      const result = await WebAssembly.instantiateStreaming(
        fetch(`/tester.wasm?v=${import.meta.env.VITE_BUILD}`),
        go.importObject,
      )
      // Run the Go main() which registers evaluateRule on globalThis
      go.run(result.instance)
      wasmReady = true
    } catch (err) {
      wasmError = err.message || 'Failed to load WASM'
      throw err
    } finally {
      wasmLoading = false
    }
  })()

  return loadPromise
}

export async function callEvaluateRule(yamlStr, messageStr, options) {
  await loadWasm()

  if (typeof globalThis.evaluateRule !== 'function') {
    throw new Error('evaluateRule not registered — WASM may have failed to initialize')
  }

  const resultJSON = globalThis.evaluateRule(yamlStr, messageStr, JSON.stringify(options))
  return JSON.parse(resultJSON)
}

// Asks the engine itself whether it would load this file. Returns '' if so, or
// the reason it would not. forKV: the file is going to a KV bucket.
export async function callValidateRules(yamlStr, forKV = false) {
  await loadWasm()
  if (typeof globalThis.validateRules !== 'function') {
    throw new Error('tester.wasm is older than this page. Build both with "npm run build" and deploy them together')
  }
  return globalThis.validateRules(yamlStr, forKV)
}
