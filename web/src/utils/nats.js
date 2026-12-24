// NATS WebSocket client wrapper for KV operations.
// Uses @nats-io/nats-core for connection and @nats-io/kv for KV operations.

import { wsconnect, credsAuthenticator } from '@nats-io/nats-core'
import { Kvm } from '@nats-io/kv'

function buildOpts(url, creds) {
  const opts = { servers: url }
  if (creds) {
    // credsAuthenticator parses with a regex that requires LF line endings and
    // no leading BOM. Normalize so Windows-saved or BOM-prefixed .creds files
    // don't blow up with "unable to parse credentials".
    const normalized = creds
      .replace(/^﻿/, '')
      .replace(/\r\n/g, '\n')
      .replace(/\r/g, '\n')
    opts.authenticator = credsAuthenticator(new TextEncoder().encode(normalized))
  }
  return opts
}

export async function testConnection({ url, creds }) {
  const nc = await wsconnect(buildOpts(url, creds))
  await nc.close()
}

// files: [{ name, text }]; the name is the key.
export async function pushFiles({ url, creds, bucket, files }) {
  const nc = await wsconnect(buildOpts(url, creds))
  try {
    const kvm = new Kvm(nc)
    const kv = await kvm.open(bucket)
    for (const f of files) {
      await kv.put(f.name, new TextEncoder().encode(f.text))
    }
  } finally {
    await nc.close()
  }
}

// Pull all keys from a KV bucket. Returns [{ key, yaml }].
export async function pullFromKV({ url, creds, bucket }) {
  const nc = await wsconnect(buildOpts(url, creds))
  try {
    const kvm = new Kvm(nc)
    const kv = await kvm.open(bucket)
    const keys = await kv.keys()
    const entries = []
    for await (const key of keys) {
      const entry = await kv.get(key)
      if (entry && entry.value) {
        entries.push({
          key,
          yaml: new TextDecoder().decode(entry.value),
        })
      }
    }
    return entries
  } finally {
    await nc.close()
  }
}
