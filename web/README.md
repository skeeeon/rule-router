# Rule Builder Web UI

A web editor for Rule Router rules: files on the left, YAML in the middle, and a test on the right that shows what the rule at the cursor does with a sample message, as you type. The checks and the test use the real rule engine, compiled to WebAssembly.

For writing many rules, or writing them with an AI assistant, `rule-cli` (`lint`, `check`, `test`, `kv pull`, `kv push`) is the better tool. This page is for reading, testing, and changing rules.

## Features

- **YAML editor**: The text is yours. Comments, order, and formatting stay as you wrote them.
- **Suggestions**: Keys and values of the rule format as you type (`Ctrl+Space` shows all that fit). Type `{` and a letter for the fields of your sample message and the variables the trigger provides, such as `{@subject.1}`.
- **Add rule**: A blank rule, or one of the templates `rule-cli new` offers.
- **Add option**: What the rule at the cursor can still have, such as a throttle, headers, or another condition. An option is offered only where it is valid.
- **Live check**: The line under the editor is the engine's own answer, from the same checks as `rule-cli lint`. Click it to go to the mistake.
- **Live test**: The rendered subject or URL, payload, and headers of every action, or why there is none. Set the subject, path, headers, query, KV data, and time to test with.
- **Schedules**: What a cron expression means, its next runs, and common choices.
- **Files**: Open files from your computer or load them from a NATS KV bucket, next to what is already open. Download them, or push them to a bucket over WebSocket; a file the router would not load is refused. The file name is the key.
- **Kept in the browser**: Open files are saved in this browser's local storage. Rules saved by the earlier form-based builder are converted the first time.
- **Reference (`?`)**: Variables, operators, templates, and triggers.
- **Light and dark themes**, and one view at a time on a phone.

## Keyboard Shortcuts

| Shortcut | Action |
|---|---|
| `Ctrl + Space` | Show suggestions |
| `Tab` / `Enter` | Accept a suggestion |
| `Cmd/Ctrl + S` | Download the file |
| `Cmd/Ctrl + F` | Find in the file |
| `Cmd/Ctrl + Z` | Undo, including added and removed rules |
| `Esc`, then `Tab` | Leave the editor with the keyboard |
| `?` | Open the reference (outside the editor) |

## Quick Start

```bash
cd web
npm install
npm run dev
```

Open http://localhost:5173 in your browser.

For checking and testing, build the WASM binary first (see [WASM Build](#wasm-build) below).

`npm test` adds every offered option to every shipped rule and asks the engine whether it accepts the result, so build the WASM binary first; without it those checks are skipped.

## Build for Production

```bash
# 1. Build the WASM test engine
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o web/public/tester.wasm ./cmd/wasm/
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" web/public/

# 2. Build the web UI
cd web
npm run build
```

Static files are output to `dist/`. Serve them with any static file server. The WASM binary and `wasm_exec.js` must be served alongside `index.html`.

## WASM Build

The rule tester compiles the Go rule engine to WebAssembly so rules can be evaluated in the browser with 100% fidelity to the production engine. This is the same code path used by `rule-cli check`.

### Building

```bash
# From the repository root:
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o web/public/tester.wasm ./cmd/wasm/
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" web/public/
```

This produces two files in `web/public/`:
- **tester.wasm** (~11 MB, much smaller compressed) — the compiled rule engine
- **wasm_exec.js** (~17 KB) — Go's WASM runtime support

Both files are gitignored and must be built locally or in CI.

### How It Works

The WASM binary (`cmd/wasm/main.go`) registers a global `evaluateRule()` function that:
1. Parses rule YAML using the same loader as `rule-cli` and `rule-router`
2. Sets up a mock processor with local KV cache (no NATS connection needed)
3. Evaluates the rule against the provided sample message
4. Returns match status and rendered actions (subject/URL, payload, headers)

It also registers `validateRules()`, which runs the same checks as `rule-cli lint`. The page loads the binary once, in the background, when it opens.

### Build Tags

Heavy dependencies (zap, prometheus, NATS client, nkeys) are excluded from the WASM binary via `//go:build` tags to minimize size. WASM-specific stubs in the following packages provide lightweight replacements:

| Package | WASM Stub | What's Excluded |
|---|---|---|
| `internal/logger` | `logger_wasm.go` | zap, viper, config — uses slog only |
| `internal/metrics` | `metrics_wasm.go` | prometheus — no-op stubs |
| `internal/rule` | `kv_context_wasm.go` | nats.go, jetstream — local cache only |
| `internal/rule` | `signature_verify_wasm.go` | nkeys — no-op verification |

These stubs only affect the WASM build target (`GOOS=js GOARCH=wasm`). The normal Go binaries are completely unchanged.

### Limitations

- **KV lookups** use mock data provided in the test panel (same format as `rule-cli check --kv-mock`). Live NATS KV is not available during testing.
- **Signature verification** (`@signature.valid`) is a no-op in the browser — it always returns false.
- **Throttle** state is not simulated — rules are evaluated as single messages. A trailing-mode action is shown tagged as deferred (with its window and key) rather than actually held.
- **Environment variables**: a browser has none, so every `${VAR}` in a rule is read as empty text. The page says so when that is a likely reason for a rejected rule.

## Rule Testing

The panel on the right tests the rule at the cursor, a moment after each change. It is the same as `rule-cli check --rule <yaml> --message <json>`.

- Paste a sample message. It can be JSON, plain text, or, for an HTTP rule, a form body with a `Content-Type` header. A schedule rule has none and is fired once.
- The subject or path is made up from the trigger, with `test` in place of each wildcard. Type another to test with that.
- Headers, query, KV data, and time are under the fold. They stay as you move between rules. The sample message stays with its file.

## How It Is Built

The text of the open files is the only state; `src/utils/document.js` reads the rest from it and never rewrites it. `src/utils/schema.js` lists what can be suggested. It is help, not validation: the engine decides what is valid. When the engine gains a key, `npm test` fails until the key is in that list.

## Tech Stack

- [Vue 3](https://vuejs.org/) — Composition API with single-file components
- [CodeMirror](https://codemirror.net/) — The YAML editor
- [yaml](https://eemeli.org/yaml/) — Finds the rules and options in the text
- [Vite](https://vitejs.dev/) — Build tool and dev server
- [Go WASM](https://go.dev/wiki/WebAssembly) — Rule engine compiled to WebAssembly for in-browser testing
- [@nats-io/nats-core](https://github.com/nats-io/nats.js) — NATS WebSocket client
- [@nats-io/kv](https://github.com/nats-io/nats.js) — NATS KV operations

## Rule Format

The builder supports the full rule YAML format used by all Rule Router applications:

- **Triggers**: NATS subject (with wildcards, optional request/reply responder + queue), HTTP path + method (paths support NATS-style wildcards too: `/webhooks/*/events`, `/api/>`), or Cron schedule + timezone — NATS and HTTP triggers support a per-trigger throttle (leading mode only)
- **Conditions**: Nested AND/OR groups, 16 operators including array operators (`any`, `all`, `none`), `in`/`not_in` membership lists, KV lookups, time-based fields. Variables resolve on both sides of a condition (`{temperature}` `gt` `{@kv.thresholds.{device.id}:max}`).
- **Actions**: Publish to a NATS subject, make HTTP requests, or `respond` to the caller, with payload templates, passthrough, merge, forEach iteration, forEach filters, headers, throttle (leading or trailing mode), plus HTTP-only options for retry and publish-response (publish the HTTP response back to a NATS subject).
- **Request/Reply**: `respond` returns a correlated response — the HTTP response on an HTTP trigger, or a NATS reply on a request/reply responder. An HTTP trigger can also set `request: true` on a NATS action to issue a NATS request and return the reply as the HTTP response (the HTTP↔NATS bridge).

## KV Push / Pull

The KV push feature connects to NATS via WebSocket using the modern `@nats-io/nats-core` client. To use it:

1. Your NATS server must have a WebSocket listener enabled (e.g., port 9222)
2. Choose **File → Push to KV**
3. Enter the WebSocket URL and bucket name, and tick the files to push
4. Optionally select a `.creds` file for authentication
5. Click **Push**

Connection settings (URL and bucket) are saved to `sessionStorage` for convenience. Credentials are held in memory only — they are not persisted.

To load existing rules from a KV bucket, choose **File → Load from KV**.
