import { parseArgs } from 'node:util';
import { readFileSync } from 'node:fs';
import { createInterface } from 'node:readline/promises';
import { Writable } from 'node:stream';
import { PlatformStore } from './store.js';
import { databaseFile } from './paths.js';
import { hashPassword } from './auth.js';

async function readPassword(): Promise<string> {
  const supplied = process.env.FRAME_ADMIN_PASSWORD;
  delete process.env.FRAME_ADMIN_PASSWORD;
  if (supplied !== undefined) return supplied;
  if (!process.stdin.isTTY) throw new Error('Set FRAME_ADMIN_PASSWORD or run interactively to enter a password');
  const silent = new Writable({ write(_chunk, _encoding, done) { done(); } });
  const input = createInterface({ input: process.stdin, output: silent, terminal: true });
  try {
    process.stdout.write('Password (12+ characters, hidden): ');
    const first = await input.question('');
    process.stdout.write('\nConfirm password: ');
    const second = await input.question('');
    process.stdout.write('\n');
    if (first !== second) throw new Error('Passwords do not match');
    return first;
  } finally { input.close(); }
}

async function main(): Promise<void> {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: { email: { type: 'string' }, workspace: { type: 'string' }, role: { type: 'string' }, file: { type: 'string' }, actor: { type: 'string' }, 'confirm-legacy': { type: 'boolean' } },
  });
  const command = positionals[0];
  if (command !== 'create-user' && command !== 'import-bookings' && command !== 'platform-role') throw new Error('Use create-user, import-bookings, or platform-role');
  const store = new PlatformStore(databaseFile());
  try {
    if (command === 'create-user') {
      if (!values.email || !values.workspace || !['admin', 'viewer'].includes(values.role ?? '')) {
        throw new Error('Required: --email user@example.com --workspace "Studio name" --role admin|viewer');
      }
      if (store.credential(values.email)) throw new Error('User already exists; no credentials were changed');
      const passwordHash = await hashPassword(await readPassword());
      const workspace = store.createWorkspace(values.workspace);
      store.createUser({ email: values.email, passwordHash, workspaceId: workspace.id, role: values.role as 'admin' | 'viewer' });
      console.log('User created. Sign in with the supplied email and password.');
    } else if (command === 'import-bookings') {
      if (!values.file || !values.actor || !values['confirm-legacy']) {
        throw new Error('Required: --file bookings.json --actor admin@example.com --confirm-legacy (may import demo data)');
      }
      const actor = store.credential(values.actor);
      if (!actor || actor.role !== 'admin') throw new Error('Import actor must be an existing administrator');
      const contents = readFileSync(values.file, 'utf8');
      const imported = store.importBookings(actor, JSON.parse(contents) as unknown);
      console.log(`Imported ${imported} booking(s) into the selected administrator's workspace. Source file unchanged.`);
    } else {
      if (!values.email || !['platform_admin', 'none'].includes(values.role ?? '')) {
        throw new Error('Required: --email user@example.com --role platform_admin|none');
      }
      const account = store.credential(values.email);
      if (!account) throw new Error('Existing account required; no platform role was changed');
      store.platform.provision(account.id, values.role === 'platform_admin' ? 'platform_admin' : null);
      console.log(values.role === 'platform_admin' ? 'Platform administrator role granted.' : 'Platform administrator role removed.');
    }
  } finally { store.close(); }
}

main().catch(error => { console.error(error instanceof Error ? error.message : 'Command failed'); process.exitCode = 1; });
