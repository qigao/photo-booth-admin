import { removeDeliveryMigration } from './schema-fixtures.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { openDatabase } from '../src/database.js';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { hashPassword, verifyPassword } from '../src/auth.js';

test('direct account creation rejects duplicates and forces a private first-login password change',async()=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Direct');
 const owner=store.createUser({email:'owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
 const a=store.devices.addLocation(owner,{name:'A'}),b=store.devices.addLocation(owner,{name:'B'});
 const session=store.createSession(owner.id);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const request=(path:string,s=session,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${s.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:body?new URLSearchParams({_csrf:s.csrf,...body}):undefined});
 const input={email:'New@Test.COM',password:'Initial-password-123',confirmation:'Initial-password-123',role:'operations',scope:'locations',locationId:a.id};
 try{
  assert.equal((await request('/members',session,{...input,_csrf:''})).status,403);
  assert.equal((await request('/members',session,{...input,confirmation:'wrong'})).status,422);
  assert.equal(store.credential(input.email),null);
  assert.equal((await request('/members',session,input)).status,303);
  const user=store.credential(input.email)!;assert.ok(user);assert.equal(user.email,'new@test.com');
  assert.ok(await verifyPassword(input.password,user.passwordHash));assert.notEqual(user.passwordHash,input.password);
  assert.equal(store.can(user,'device.diagnose',a.id),true);assert.equal(store.can(user,'device.diagnose',b.id),false);
  assert.equal((await request('/members',session,input)).status,422);
  assert.equal(store.memberDirectory(owner).length,2);
  const staff=store.createSession(user.id),other=store.createSession(user.id);
  const blocked=await request('/devices',staff);assert.equal(blocked.headers.get('location'),'/password');
  assert.equal((await request('/password',staff)).status,200);
  const change={password:'Replacement-password-123',confirmation:'Replacement-password-123'};
  assert.equal((await request('/password',staff,{...change,_csrf:''})).status,403);
  assert.equal((await request('/password',staff,{...change,password:input.password,confirmation:input.password})).status,422);
  assert.equal((await request('/password',staff,change)).status,303);
  assert.equal(store.session(other.token),null);
  assert.equal((await request('/devices',staff)).status,200);
  assert.ok(await verifyPassword(change.password,store.credential(user.email)!.passwordHash));
  assert.doesNotMatch(JSON.stringify(store.audit(w.id)),/Initial-password|Replacement-password|scrypt:/);
  assert.equal((await request('/password',staff,{...change,password:'Another-password-123',confirmation:'Another-password-123'})).status,422);
  assert.equal((await request('/members/invitations',session,input)).status,404);
  assert.equal((await request('/join/old-token')).status,404);
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});

test('direct provisioning rechecks revoked grants and rolls back invalid scopes',async()=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Atomic'),other=store.createWorkspace('Foreign');
 const owner=store.createUser({email:'atomic-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
 const replacement=store.createUser({email:'replacement@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
 const foreign=store.createUser({email:'foreign@test.com',passwordHash:'unused',workspaceId:other.id,role:'admin'});
 const location=store.devices.addLocation(foreign,{name:'Foreign'});
 const input={email:'atomic-new@test.com',passwordHash:await hashPassword('Valid-password-123'),role:'viewer' as const,locationIds:null};
 try{
  assert.throws(()=>store.createMember(owner,{...input,locationIds:[location.id]}),/locations/i);
  assert.equal(store.credential(input.email),null);
  assert.throws(()=>store.createMember(owner,{...input,role:'owner',locationIds:[]}),/owner/i);
  assert.throws(()=>store.createMember(owner,{...input,email:foreign.email}),/already/i);
  assert.equal(store.memberships.memberships(foreign.id).length,1);
  store.memberships.disable(replacement,owner.id);
  assert.throws(()=>store.createMember(owner,input),/permission/i);
  assert.equal(store.credential(input.email),null);
 }finally{store.close();}
});

test('initial password login redirects to password change while existing credentials remain compatible',async()=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Login');
 const password='Original-password-123';
 const owner=store.createUser({email:'login-owner@test.com',passwordHash:await hashPassword(password),workspaceId:w.id,role:'admin'});
 const member=store.createMember(owner,{email:'login-new@test.com',passwordHash:await hashPassword(password),role:'viewer',locationIds:null});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try{
  for(const [email,target] of [[owner.email,'/'],[member.email,'/password']]){
   const page=await fetch(base+'/login');const cookie=page.headers.get('set-cookie')!.split(';')[0];
   const csrf=(await page.text()).match(/name="_csrf" value="([a-f0-9]+)"/)![1];
   const response=await fetch(base+'/login',{redirect:'manual',method:'POST',headers:{Cookie:cookie,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:csrf,email,password})});
   assert.equal(response.status,303);assert.equal(response.headers.get('location'),target);
  }
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});

test('account creation and password updates roll back when audit persistence fails',async()=>{
 const validHash=await hashPassword('Valid-password-123');
 const dir=mkdtempSync(join(tmpdir(),'direct-atomic-'));const file=join(dir,'app.db');const store=new PlatformStore(file);const db=new DatabaseSync(file);
 try{
  const w=store.createWorkspace('Rollback');const owner=store.createUser({email:'rollback@test.com',passwordHash:'old',workspaceId:w.id,role:'admin'});
  db.exec("CREATE TRIGGER fail_member_audit BEFORE INSERT ON audit WHEN NEW.action='member.created' BEGIN SELECT RAISE(ABORT,'audit unavailable'); END;");
  assert.throws(()=>store.createMember(owner,{email:'new-rollback@test.com',passwordHash:validHash,role:'viewer',locationIds:null}),/audit unavailable/);
  assert.equal(store.credential('new-rollback@test.com'),null);assert.equal(store.memberDirectory(owner).length,1);
  const first=store.createSession(owner.id),other=store.createSession(owner.id);
  db.exec("CREATE TRIGGER fail_password_audit BEFORE INSERT ON audit WHEN NEW.action='auth.password_changed' BEGIN SELECT RAISE(ABORT,'audit unavailable'); END;");
  assert.throws(()=>store.changePassword(first.token,'old',validHash),/audit unavailable/);
  assert.equal(store.credential(owner.email)!.passwordHash,'old');assert.ok(store.session(other.token));
 }finally{db.close();store.close();rmSync(dir,{recursive:true,force:true});}
});

test('migration 17 revokes pending invitations without changing existing passwords or grants',()=>{
 const dir=mkdtempSync(join(tmpdir(),'direct-migration-'));const file=join(dir,'app.db');let store=new PlatformStore(file);
 try{
  const w=store.createWorkspace('Upgrade');const owner=store.createUser({email:'upgrade@test.com',passwordHash:'existing-hash',workspaceId:w.id,role:'admin'});
  const invitation=store.invitations.create(owner,{email:'pending@test.com',role:'viewer',locationIds:null});
  store.close();
  const before=new DatabaseSync(file);removeDeliveryMigration(before);before.exec('ALTER TABLE users DROP COLUMN must_change_password; DELETE FROM schema_migrations WHERE version=17;');before.close();
  const upgraded=openDatabase(file);assert.ok(upgraded.prepare('SELECT revoked_at FROM invitations WHERE id=?').get(invitation.id)!.revoked_at);upgraded.close();
  store=new PlatformStore(file);
  assert.equal(store.credential(owner.email)!.passwordHash,'existing-hash');assert.equal(store.credential(owner.email)!.mustChangePassword,0);
  assert.equal(store.memberships.grants(owner.id,w.id)[0].role,'owner');assert.equal(store.invitations.preview(invitation.token),null);
 }finally{store.close();rmSync(dir,{recursive:true,force:true});}
});

test('known foreign account IDs cannot be attached by either member mutation',async()=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Local'),foreign=store.createWorkspace('Foreign');
 const owner=store.createUser({email:'local-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
 const outsider=store.createUser({email:'outsider@test.com',passwordHash:'unused',workspaceId:foreign.id,role:'viewer'});
 const session=store.createSession(owner.id);const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 try{
  for(const operation of ['replace','add-grant']){
   const response=await fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/members/${outsider.id}`,{redirect:'manual',method:'POST',headers:{Cookie:`frame_session=${session.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:session.csrf,role:'owner',scope:'workspace',operation})});
   assert.equal(response.status,422);assert.equal(store.memberships.memberships(outsider.id).length,1);
  }
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});

test('direct provisioning and password replacement reject malformed password hashes',()=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Hash validation');
 const owner=store.createUser({email:'hash-owner@test.com',passwordHash:'old',workspaceId:w.id,role:'admin'});
 try{
  assert.throws(()=>store.createMember(owner,{email:'invalid-hash@test.com',passwordHash:'plaintext',role:'viewer',locationIds:null}),/password/i);
  assert.equal(store.credential('invalid-hash@test.com'),null);
  const session=store.createSession(owner.id);
  assert.throws(()=>store.changePassword(session.token,'old','plaintext'),/password/i);
  assert.equal(store.credential(owner.email)!.passwordHash,'old');
 }finally{store.close();}
});

test('login cannot issue a session from a password snapshot replaced during verification',async(t)=>{
 const store=new PlatformStore(':memory:');const w=store.createWorkspace('Login race');
 const oldPassword='Old-password-123',oldHash=await hashPassword(oldPassword),newHash=await hashPassword('New-password-123');
 const owner=store.createUser({email:'race-owner@test.com',passwordHash:oldHash,workspaceId:w.id,role:'admin'});
 const active=store.createSession(owner.id);const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try{
  const page=await fetch(base+'/login');const cookie=page.headers.get('set-cookie')!.split(';')[0];const csrf=(await page.text()).match(/name="_csrf" value="([a-f0-9]+)"/)![1];
  const readCredential=store.credential.bind(store);let replaced=false;
  // Keep the real snapshot and password verification; deterministically perform the concurrent write after the snapshot read.
  t.mock.method(store,'credential',(email:string)=>{const snapshot=readCredential(email);if(!replaced){replaced=true;store.changePassword(active.token,oldHash,newHash);}return snapshot;});
  const response=await fetch(base+'/login',{redirect:'manual',method:'POST',headers:{Cookie:cookie,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:csrf,email:owner.email,password:oldPassword})});
  assert.equal(response.status,401);assert.equal(response.headers.get('set-cookie'),null);assert.equal(readCredential(owner.email)!.passwordHash,newHash);
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});
