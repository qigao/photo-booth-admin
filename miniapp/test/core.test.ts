import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parseScan, launchScan, previewBatch, providerFor, sessionAfterStatus, validOrigin, destinationAfterLogin } from '../src/core'
const origin = 'https://photos.example.com', token = 'abcDEF0123456789_-'
test('accepts only scoped supported customer paths', () => {
 assert.deepEqual(parseScan(`${origin}/customer/claim/${token}`, origin), {kind:'claim',token})
 assert.equal(parseScan(`/customer/printer/${token}`, origin).kind, 'printer')
 for (const input of [`http://photos.example.com/customer/claim/${token}`,`https://evil.test/customer/claim/${token}`,`${origin}.evil.test/customer/claim/${token}`,`/customer/claim/${token}?next=evil`,`/customer/claim/../${token}`,`//evil.test/customer/claim/${token}`]) assert.throws(() => parseScan(input, origin))
})
test('binding tokens are not accepted by the mini-program scanner', () => { assert.throws(() => parseScan(token,origin)); assert.throws(() => parseScan(`/customer/link/${token}`,origin)) })
test('launch query decoding and malformed inputs', () => { assert.equal(launchScan({q:encodeURIComponent(`${origin}/customer/claim/${token}`)},origin)?.token,token); assert.throws(()=>launchScan({q:'%'},origin)); assert.equal(launchScan({},origin),null) })
test('platform payment identity and auth expiry do not fall back', () => { assert.equal(providerFor('weapp'),'wechat'); assert.equal(providerFor('alipay'),'alipay'); assert.throws(()=>providerFor('h5')); assert.equal(sessionAfterStatus('secret',401),''); assert.equal(sessionAfterStatus('secret',403),'secret'); assert.equal(validOrigin('http://localhost'),false) })
test('login opens the only paid album directly, but keeps the list for multiple albums', () => {
 assert.equal(destinationAfterLogin([{ orderId: 'paid-1', paid: true }]), '/pages/album/index?id=paid-1')
 assert.equal(destinationAfterLogin([{ orderId: 'paid-1', paid: true }, { orderId: 'paid-2', paid: true }]), null)
 assert.equal(destinationAfterLogin([{ orderId: 'pending-1', paid: false }]), null)
})
test('accepts tenant-scoped field printer QR for paid album printing', () => {
 const parsed = parseScan('frame://printer?operator_id=tenant-a&printer_id=printer-1', origin)
 assert.deepEqual(parsed, { kind: 'printer', token: 'field:printer-1', operatorId: 'tenant-a', printerId: 'printer-1' })
})

import { captureLaunch, takeLaunch } from '../src/launch'
test('cold and warm launch tickets remain pending until login consumes them once', () => {
 captureLaunch({kind:'claim',token})
 assert.deepEqual(takeLaunch(origin),{kind:'claim',token})
 assert.equal(takeLaunch(origin),null)
 captureLaunch({qrCode:`${origin}/customer/printer/${token}`})
 captureLaunch(undefined)
 assert.equal(takeLaunch(origin)?.kind,'printer')
 assert.equal(takeLaunch(origin),null)
})
test('launch does not promote arbitrary raw token into account authorization', () => {
 assert.throws(()=>launchScan({scene:token},origin))
 assert.throws(()=>launchScan({kind:'admin',token},origin))
 assert.throws(()=>parseScan(`${origin}/customer/link/${token}`,origin))
})
test('photo previews advance through bounded unloaded batches', () => {
 assert.deepEqual(previewBatch([0,1,2,3], {}, 2), [0,1])
 assert.deepEqual(previewBatch([0,1,2,3], {0:'url',1:'url'}, 2), [2,3])
 assert.deepEqual(previewBatch([0,1,2,3], {0:'url',2:'url'}, 2), [1,3])
 assert.deepEqual(previewBatch([0,1], {}, 0), [])
})

import { commitLogin } from '../src/core'
test('late login cannot overwrite first completed login or a changed account',()=>{
 let stored=''
 const read=()=>stored,write=(value:string)=>{stored=value}
 const first='first_login_token_123456',second='second_login_token_12345'
 commitLogin('',first,read,write)
 assert.throws(()=>commitLogin('',second,read,write),/账户已变化/)
 assert.equal(stored,first)
 assert.throws(()=>commitLogin(first,undefined,read,write),/响应无效/)
 assert.equal(stored,first)
})
