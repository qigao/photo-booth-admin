import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { createApp } from '../src/app.js';
import { PlatformStore } from '../src/store.js';
import { attachRuntime } from '../src/devices/runtime.js';

test('secure application refuses missing or non-canonical public origins before serving requests', () => {
  const store = new PlatformStore(':memory:');
  try {
    for (const publicOrigin of [undefined, '', 'http://admin.example.test', 'https://user:secret@admin.example.test', 'https://admin.example.test/path', 'https://admin.example.test/', 'https://admin.example.test?x=1', 'https://admin.example.test#fragment', ' https://admin.example.test', 'https://ADMIN.example.test', 'https://admin.example.test:443', 'https://admin.example.test/../', 'not a URL']) {
      assert.throws(() => createApp({store, secureCookies:true, publicOrigin}), /public origin/i, String(publicOrigin));
    }
    assert.doesNotThrow(() => createApp({store, secureCookies:true, publicOrigin:'https://admin.example.test:8443'}));
    assert.doesNotThrow(() => createApp({store}));
  } finally { store.close(); }
});

test('runtime refuses invalid configured browser origin before starting broker observations', async () => {
  const store = new PlatformStore(':memory:');
  const server = createServer();
  let runtime: Awaited<ReturnType<typeof attachRuntime>> | undefined;
  try {
    await assert.rejects(async () => { runtime = await attachRuntime(server, store, {publicOrigin:'https://admin.example.test/path'}); }, /public origin/i);
  } finally { await runtime?.close(); store.close(); }
});
