import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm, writeFile, readFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { PlatformStore } from '../src/store.js';

test('operator CLI provisions users without exposing passwords and explicitly imports legacy data', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-cli-'));
  const database = join(dir, 'admin.sqlite');
  const cli = fileURLToPath(new URL('../src/manage.ts', import.meta.url));
  const invoke = (...args: string[]) => spawnSync(process.execPath, ['--import', 'tsx', cli, ...args], {
    env: { ...process.env, FRAME_DATABASE: database, FRAME_ADMIN_PASSWORD: 'CLI-only-test-password-123' }, encoding: 'utf8',
  });
  try {
    const created = invoke('create-user', '--email', 'admin@example.com', '--workspace', 'CLI Studio', '--role', 'admin');
    assert.equal(created.status, 0, created.stderr);
    assert.doesNotMatch(created.stdout + created.stderr, /CLI-only-test-password-123/);
    assert.notEqual(invoke('create-user', '--email', 'admin@example.com', '--workspace', 'CLI Studio', '--role', 'admin').status, 0);
    const legacy = join(dir, 'bookings.json');
    await writeFile(legacy, JSON.stringify([{ id: 'legacy-cli', name: 'Imported event', email: 'client@example.com', date: '2026-10-12', booth: 'Classic', amount: 125.5, status: 'Confirmed' }]));
    assert.notEqual(invoke('import-bookings', '--file', legacy, '--actor', 'admin@example.com').status, 0);
    assert.equal(invoke('import-bookings', '--file', legacy, '--actor', 'admin@example.com', '--confirm-legacy').status, 0);
    const again = invoke('import-bookings', '--file', legacy, '--actor', 'admin@example.com', '--confirm-legacy');
    assert.equal(again.status, 0, again.stderr);
    const store = new PlatformStore(database);
    try {
      const user = store.credential('admin@example.com')!;
      assert.notEqual(user.passwordHash, 'CLI-only-test-password-123');
      assert.equal(store.bookings(user.workspaceId).length, 1);
      assert.equal(store.bookings(user.workspaceId)[0].amount, 125.5);
    } finally { store.close(); }
    const demo = () => spawnSync(process.execPath, ['--import', 'tsx', fileURLToPath(new URL('../src/analytics-demo.ts', import.meta.url)), 'admin@example.com'], {env:{...process.env,FRAME_DATABASE:database},encoding:'utf8'});
    const firstDemo=demo();assert.equal(firstDemo.status,0,firstDemo.stderr);
    const secondDemo=demo();assert.equal(secondDemo.status,0,secondDemo.stderr);
    assert.match(secondDemo.stdout,/Added 0 simulated payments and 0 refunds/);
    assert.match(await readFile(legacy, 'utf8'), /legacy-cli/);
  } finally { await rm(dir, { recursive: true, force: true }); }
});
