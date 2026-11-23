import assert from 'node:assert/strict';
import { appendFileSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { test } from 'node:test';
import { backupDatabase, inspectDatabase, restoreDatabase } from '../tools/recovery.js';

test('backs up committed WAL data and refuses an existing or corrupted restore', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'frame-recovery-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const source = join(dir, 'source.sqlite');
  const bundle = join(dir, 'bundle');
  const target = join(dir, 'target.sqlite');
  const db = new DatabaseSync(source);
  try {
    db.exec('PRAGMA journal_mode=WAL; CREATE TABLE schema_migrations(version INTEGER); INSERT INTO schema_migrations VALUES (1)');
    db.exec('CREATE TABLE records(value INTEGER); INSERT INTO records VALUES (1)');
    const before = inspectDatabase(source);
    const manifest = await backupDatabase(source, bundle);
    assert.deepEqual(manifest.tables, before.tables);
    db.exec('INSERT INTO records VALUES (2)');
    await restoreDatabase(bundle, target);
    assert.deepEqual(inspectDatabase(target), before);
    assert.equal(inspectDatabase(source).tables.records?.rows, 2);
    await assert.rejects(restoreDatabase(bundle, target), /exist/i);
    await assert.rejects(backupDatabase(source, bundle), /exist/i);
    appendFileSync(join(bundle, 'database.sqlite'), 'corruption');
    await assert.rejects(restoreDatabase(bundle, join(dir, 'corrupt.sqlite')), /checksum/i);
  } finally {
    db.close();
  }
});

test('inspection reads all tables from one snapshot during a concurrent WAL commit', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'frame-inspection-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, 'source.sqlite');
  const writer = new DatabaseSync(file);
  const prepare = DatabaseSync.prototype.prepare;
  let committed = false;
  try {
    writer.exec('PRAGMA journal_mode=WAL; CREATE TABLE schema_migrations(version INTEGER); INSERT INTO schema_migrations VALUES (1)');
    writer.exec('CREATE TABLE a(v INTEGER); CREATE TABLE z(v INTEGER); INSERT INTO a VALUES (0); INSERT INTO z VALUES (0)');
    DatabaseSync.prototype.prepare = function (sql: string) {
      if (sql.startsWith('SELECT * FROM "z"') && !committed) {
        writer.exec('BEGIN IMMEDIATE; UPDATE a SET v=1; UPDATE z SET v=1; COMMIT');
        committed = true;
      }
      return prepare.call(this, sql);
    };
    const snapshot = inspectDatabase(file);
    assert.ok(committed);
    assert.equal(snapshot.tables.a?.sha256, snapshot.tables.z?.sha256);
  } finally {
    DatabaseSync.prototype.prepare = prepare;
    writer.close();
  }
});
