import { DatabaseSync } from 'node:sqlite';
import { writeFileSync } from 'node:fs';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { resolve } from 'node:path';

const databaseFile = () => process.env.FRAME_DATABASE
  ? resolve(process.env.FRAME_DATABASE)
  : fileURLToPath(new URL('../data/admin.sqlite', import.meta.url));

type Row = Record<string, unknown>;
type QueryDatabase = { prepare(sql: string): { all(...parameters: unknown[]): unknown[] } };

export type MigrationSnapshot = {
  version: 1
  source: 'legacy-node'
  exported_at: string
  operators: Array<{ id: string; name: string; slug: string }>
  users: Array<{ id: string; operator_id: string; username: string; role: 'admin' | 'viewer' }>
  locations: Array<{ id: string; operator_id: string; name: string; address: string; latitude: number | null; longitude: number | null }>
  devices: Array<{ id: string; operator_id: string; location_id: string; name: string; serial: string; model: string; status: string }>
};

const text = (row: Row, key: string): string => typeof row[key] === 'string' ? row[key] as string : '';
const nullableNumber = (row: Row, key: string): number | null => typeof row[key] === 'number' ? row[key] as number : null;

export function deriveUsername(identifier: string): string {
  const value = identifier.trim().toLowerCase();
  const username = value.includes('@') ? value.slice(0, value.indexOf('@')) : value;
  if (!/^[a-z0-9][a-z0-9._-]{0,63}$/.test(username)) {
    throw new Error(`Cannot derive a username from legacy account ${identifier}`);
  }
  return username;
}

export function deriveOperatorSlug(name: string): string {
  const slug = name.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 62);
  if (!/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(slug)) {
    throw new Error(`Cannot derive an operator slug from ${name}`);
  }
  return slug;
}

export function exportLegacySnapshot(db: QueryDatabase): MigrationSnapshot {
  const rows = <T extends Row>(sql: string): T[] => db.prepare(sql).all() as T[];
  const workspaceRows = rows('SELECT id,name FROM workspaces ORDER BY id');
  const operators = workspaceRows.map(row => ({ id: text(row, 'id'), name: text(row, 'name'), slug: deriveOperatorSlug(text(row, 'name')) }));
  const slugs = new Set<string>();
  for (const operator of operators) {
    if (!operator.id || !operator.name || slugs.has(operator.slug)) throw new Error(`Operator slug is missing or duplicated for ${operator.id}`);
    slugs.add(operator.slug);
  }

  const users = rows('SELECT id,email,workspace_id AS operator_id,role FROM users ORDER BY id').map(row => ({
    id: text(row, 'id'), operator_id: text(row, 'operator_id'), username: deriveUsername(text(row, 'email')), role: text(row, 'role') === 'admin' ? 'admin' as const : 'viewer' as const,
  }));
  const userKeys = new Set<string>();
  for (const user of users) {
    const key = `${user.operator_id}\0${user.username}`;
    if (userKeys.has(key)) throw new Error(`Username ${user.username} is duplicated in operator ${user.operator_id}`);
    userKeys.add(key);
  }

  const locations = rows('SELECT id,workspace_id AS operator_id,name,address,latitude,longitude FROM locations WHERE deleted_at IS NULL ORDER BY id').map(row => ({
    id: text(row, 'id'), operator_id: text(row, 'operator_id'), name: text(row, 'name'), address: text(row, 'address'), latitude: nullableNumber(row, 'latitude'), longitude: nullableNumber(row, 'longitude'),
  }));
  const devices = rows("SELECT id,workspace_id AS operator_id,location_id,name,serial,model,connection_state FROM devices WHERE deleted_at IS NULL ORDER BY id").map(row => ({
    id: text(row, 'id'), operator_id: text(row, 'operator_id'), location_id: text(row, 'location_id'), name: text(row, 'name'), serial: text(row, 'serial').toUpperCase(), model: text(row, 'model'), status: text(row, 'connection_state'),
  }));

  return { version: 1, source: 'legacy-node', exported_at: new Date().toISOString(), operators, users, locations, devices };
}

function parseArgs(argv: string[]): { input: string; output: string } {
  let input = databaseFile();
  let output = '';
  for (let index = 0; index < argv.length; index++) {
    const arg = argv[index];
    if (arg === '--database') input = argv[++index] ?? '';
    else if (arg === '--output') output = argv[++index] ?? '';
    else if (arg === '--help') { console.log('Usage: npm run migration:export -- --database data/admin.sqlite --output migration.json'); process.exit(0); }
    else throw new Error(`Unknown argument ${arg}`);
  }
  if (!input || !output) throw new Error('Both --database and --output are required');
  return { input, output };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = parseArgs(process.argv.slice(2));
  const db = new DatabaseSync(args.input, { readOnly: true });
  try {
    const snapshot = exportLegacySnapshot(db);
    writeFileSync(args.output, `${JSON.stringify(snapshot, null, 2)}\n`, { encoding: 'utf8', flag: 'wx' });
    console.log(`Wrote migration snapshot to ${args.output}; no source data was changed.`);
  } finally {
    db.close();
  }
}
