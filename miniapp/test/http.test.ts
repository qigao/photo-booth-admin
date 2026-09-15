import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createApi, Transport } from '../src/http'
const origin='https://photos.example.com'
test('mutations default to JSON object and use Bearer only',async()=>{
 let captured:Parameters<Transport>[0]|undefined
 const api=createApi(origin,async request=>{captured=request;return {statusCode:204,data:undefined}},()=> 'token',()=>{})
 await api('/printers/test/print','POST')
 assert.equal(captured?.url,'https://photos.example.com/api/v1/customer/printers/test/print')
 assert.deepEqual(captured?.data,{})
 assert.deepEqual(captured?.header,{'Content-Type':'application/json',Authorization:'Bearer token'})
})
test('stale account response never clears or exposes newer session',async()=>{
 let session='old', cleared=false
 const api=createApi(origin,async()=>{session='new';return {statusCode:401,data:{}}},()=>session,()=>{cleared=true})
 await assert.rejects(api('/albums'),/账户已变化/)
 assert.equal(cleared,false)
 const success=createApi(origin,async()=>{session='third';return {statusCode:200,data:{albums:['private']}}},()=>session,()=>{})
 await assert.rejects(success('/albums'),/账户已变化/)
})
test('401 clears current auth but business failures preserve it and no automatic retries occur',async()=>{
 let session='valid',calls=0
 const api=createApi(origin,async()=>{calls++;return {statusCode:403,data:{error:{message:'无权操作'}}}},()=>session,()=>{session=''})
 await assert.rejects(api('/claims','POST',{token:'claim'}),/无权操作/)
 assert.equal(session,'valid');assert.equal(calls,1)
 const expired=createApi(origin,async()=>({statusCode:401,data:{}}),()=>session,()=>{session=''})
 await assert.rejects(expired('/albums'),/登录已过期/);assert.equal(session,'')
})
test('missing origin and auth fail before sending; public login sends no session header',async()=>{
 let called=false
 const transport:Transport=async request=>{called=true;assert.equal(request.header.Authorization,undefined);return {statusCode:200,data:{}}}
 await assert.rejects(createApi('',transport,()=>'',()=>{})('/config','GET',undefined,false),/未配置/)
 await assert.rejects(createApi(origin,transport,()=>'',()=>{})('/albums'),/登录/);assert.equal(called,false)
 await createApi(origin,transport,()=>'private',()=>{})('/login','POST',{provider:'wechat',code:'code'},false);assert.equal(called,true)
})

test('every authenticated auth loss redirects and discards response data',async()=>{
 let redirects=0,session='valid'
 const api=createApi(origin,async()=>({statusCode:401,data:{url:'private'}}),()=>session,()=>{session=''},()=>{redirects++})
 await assert.rejects(api('/albums/a/photos/0'),/登录已过期/)
 assert.equal(redirects,1);assert.equal(session,'')
})

test('network rejection after session change discards old page; ordinary failure preserves current session',async()=>{
 let session='old',redirects=0
 const stale=createApi(origin,async()=>{session='new';throw new Error('offline')},()=>session,()=>{session=''},()=>{redirects++})
 await assert.rejects(stale('/albums'),/账户已变化/)
 assert.equal(redirects,1);assert.equal(session,'new')
 const offline=createApi(origin,async()=>{throw new Error('offline')},()=>session,()=>{session=''},()=>{redirects++})
 await assert.rejects(offline('/albums'),/网络连接失败/)
 assert.equal(redirects,1);assert.equal(session,'new')
})
