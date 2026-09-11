import { DatabaseSync } from 'node:sqlite';
import { createHash } from 'node:crypto';
import { createReadStream, mkdirSync, writeFileSync, readFileSync, copyFileSync, constants, statSync, existsSync } from 'node:fs';
import { join, resolve } from 'node:path';

export interface DatabaseInspection { schema:number; tables:Record<string,{rows:number;sha256:string}> }
export interface RecoveryManifest extends DatabaseInspection { format:1; createdAt:string; database:'database.sqlite'; sha256:string; bytes:number }
const identifier=(name:string)=>'"'+name.replaceAll('"','""')+'"';
async function checksum(file:string):Promise<string>{const hash=createHash('sha256');for await(const chunk of createReadStream(file))hash.update(chunk);return hash.digest('hex');}

/** Logical verification is performed on the frozen snapshot, never across changing live tables. */
export function inspectDatabase(file:string):DatabaseInspection {
  const db=new DatabaseSync(resolve(file),{readOnly:true});
  try {
    db.exec('BEGIN');
    if(db.prepare('PRAGMA integrity_check').get()?.integrity_check!=='ok')throw new Error('Database integrity check failed');
    if(db.prepare('PRAGMA foreign_key_check').all().length)throw new Error('Database foreign-key check failed');
    const schema=Number(db.prepare('SELECT MAX(version) version FROM schema_migrations').get()?.version);
    if(!Number.isSafeInteger(schema)||schema<1)throw new Error('Invalid database schema version');
    const tables:DatabaseInspection['tables']={};
    for(const row of db.prepare("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name").all()){
      const name=String(row.name),quoted=identifier(name);
      const columns=db.prepare(`PRAGMA table_info(${quoted})`).all().map(c=>identifier(String(c.name)));
      const hash=createHash('sha256');let rows=0;
      for(const value of db.prepare(`SELECT * FROM ${quoted} ORDER BY ${columns.join(',')}`).iterate()){
        hash.update(JSON.stringify(value)+'\n');rows++;
      }
      tables[name]={rows,sha256:hash.digest('hex')};
    }
    db.exec('COMMIT');
    return {schema,tables};
  } finally {if(db.isTransaction)db.exec('ROLLBACK');db.close();}
}

export async function backupDatabase(source:string,bundle:string):Promise<RecoveryManifest>{
  const sourcePath=resolve(source),directory=resolve(bundle);
  if(!statSync(sourcePath).isFile())throw new Error('Source must be a database file');
  mkdirSync(directory,{mode:0o700}); // Exclusive directory creation: never reuse or overwrite a bundle.
  const snapshot=join(directory,'database.sqlite');
  const db=new DatabaseSync(sourcePath,{readOnly:true});
  try {db.exec('PRAGMA busy_timeout=5000');db.prepare('VACUUM INTO ?').run(snapshot);}
  finally {db.close();}
  const inspection=inspectDatabase(snapshot);
  const manifest:RecoveryManifest={format:1,createdAt:new Date().toISOString(),database:'database.sqlite',sha256:await checksum(snapshot),bytes:statSync(snapshot).size,...inspection};
  writeFileSync(join(directory,'manifest.json'),JSON.stringify(manifest,null,2)+'\n',{flag:'wx',mode:0o600});
  return manifest;
}

export async function restoreDatabase(bundle:string,target:string):Promise<RecoveryManifest>{
  const directory=resolve(bundle),destination=resolve(target),manifestPath=join(directory,'manifest.json');
  if([destination,destination+'-wal',destination+'-shm',destination+'-journal'].some(file=>existsSync(file)))throw new Error('Restore destination or SQLite sidecar already exists');
  if(statSync(manifestPath).size>1024*1024)throw new Error('Manifest exceeds size limit');
  const manifest=JSON.parse(readFileSync(manifestPath,'utf8')) as RecoveryManifest;
  if(manifest.format!==1||manifest.database!=='database.sqlite'||!Number.isSafeInteger(manifest.schema)||manifest.schema<1||!Number.isSafeInteger(manifest.bytes)||manifest.bytes<1||typeof manifest.sha256!=='string'||!/^[a-f0-9]{64}$/.test(manifest.sha256)||!manifest.tables||typeof manifest.tables!=='object')throw new Error('Invalid recovery manifest');
  const snapshot=join(directory,'database.sqlite');
  if(statSync(snapshot).size!==manifest.bytes||await checksum(snapshot)!==manifest.sha256)throw new Error('Backup checksum mismatch');
  copyFileSync(snapshot,destination,constants.COPYFILE_EXCL);
  // Verify the actual copied bytes too; a source change between checks must not pass.
  if(await checksum(destination)!==manifest.sha256)throw new Error('Restored checksum mismatch; target must remain offline');
  const actual=inspectDatabase(destination);
  if(actual.schema!==manifest.schema||JSON.stringify(actual.tables)!==JSON.stringify(manifest.tables))throw new Error('Restored logical manifest mismatch; target must remain offline');
  return manifest;
}
