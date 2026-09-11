import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {PlatformStore} from '../src/store.js';
import {createApp} from '../src/app.js';
import {openDatabase} from '../src/database.js';
import {queryAudit} from '../src/audit-query.js';
test('audit date filters use inclusive Shanghai calendar days at exact UTC boundaries',()=>{
 const db=openDatabase(':memory:');try{
  db.exec("INSERT INTO workspaces VALUES ('w','Calendar')");const start=Date.parse('2026-01-01T00:00:00+08:00'),end=start+86400000;
  const insert=db.prepare("INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES ('w','u','test',?,'ok',?)");
  for(const [name,at] of [['before',start-1],['first',start],['last',end-1],['after',end]] as const)insert.run(name,at);
  const result=queryAudit(db,'w',{from:'2026-01-01',to:'2026-01-01'});assert.deepEqual(result.rows.map(r=>r.target),['last','first']);
  insert.run('leap',Date.parse('2024-02-29T00:00:00+08:00'));
  assert.equal(queryAudit(db,'w',{from:'2024-02-29',to:'2024-02-29'}).total,1);
  assert.throws(()=>queryAudit(db,'w',{from:'2026-01-02',to:'2026-01-01'}),/date range/);
 }finally{db.close();}
});
test('audit search reaches old rows with stable workspace-scoped paging and fresh authority',()=>{
 const store=new PlatformStore(':memory:');try{
  const ws=store.createWorkspace('Audit'),actor=store.createUser({email:'audit@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),other=store.createUser({email:'foreign-audit@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Other').id,role:'admin'});
  for(let i=0;i<250;i++)store.recordAudit(actor,'test.action','target-'+i,'ok');store.recordAudit(other,'test.action','foreign','ok');
  const first=store.queryAudit(actor,{action:'test.action'});assert.equal(first.total,250);assert.equal(first.rows.length,100);
  store.recordAudit(actor,'test.action','newest','ok');const second=store.queryAudit(actor,{...first.filters,page:2});assert.equal(second.total,250);assert.equal(second.rows[0]!.target,'target-149');
  assert.equal(store.queryAudit(actor,{...first.filters,page:3}).rows.at(-1)!.target,'target-0');
  assert.equal(store.queryAudit(actor,{actorId:other.id}).total,0);assert.equal(store.queryAudit(actor,{target:'target-1'}).total,1);
  assert.throws(()=>store.queryAudit(actor,{from:'2026-02-30'}),/date/);assert.throws(()=>store.queryAudit(actor,{page:0}),/page/);
  const staff=store.createUser({email:'audit-staff@test.com',passwordHash:'unused',workspaceId:ws.id,role:'viewer'}),loc=store.devices.addLocation(actor,{name:'Shop'});store.memberships.setMember(actor,staff.id,'finance',[loc.id]);assert.throws(()=>store.queryAudit(staff,{}),/Permission/);
  store.memberships.setMember(actor,staff.id,'finance',null);assert.ok(store.queryAudit(staff,{}).total>0);store.memberships.setMember(actor,staff.id,'viewer',null);assert.throws(()=>store.queryAudit(staff,{}),/Permission/);
 }finally{store.close();}
});
test('audit export requires CSRF, escapes formulas, retains the selected snapshot and audits the download',async()=>{
 const store=new PlatformStore(':memory:'),actor=store.createUser({email:'audit-export@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Audit').id,role:'admin'});store.recordAudit(actor,'test.export',' =1+1','<script>unsafe</script>');
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(actor.id);
 const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
 try{
  const exact=store.queryAudit(actor,{target:' =1+1'});assert.equal(exact.total,1);assert.equal(exact.filters.target,' =1+1');
  const page=await request('/audit?action=test.export');assert.equal(page.status,200);const html=await page.text();assert.match(html,/&lt;script&gt;/);assert.match(html,/Export audit/);
  const throughId=store.queryAudit(actor,{action:'test.export'}).filters.throughId;store.recordAudit(actor,'test.export','after-snapshot','ok');
  assert.equal((await request('/audit/export.csv',{_csrf:'bad'})).status,403);
  const exported=await request('/audit/export.csv',{action:'test.export',throughId:String(throughId)});assert.equal(exported.status,200);assert.match(exported.headers.get('content-disposition')??'',/attachment/);const csv=await exported.text();assert.match(csv,/' =1\+1/);assert.doesNotMatch(csv,/after-snapshot/);
  assert.ok(store.audit(actor.workspaceId).some(e=>e.action==='audit.exported'));
  for(let i=0;i<5001;i++)store.recordAudit(actor,'test.bulk',String(i),'ok');
  assert.equal((await request('/audit/export.csv',{action:'test.bulk'})).status,422);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
