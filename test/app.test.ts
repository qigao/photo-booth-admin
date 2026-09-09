import type { AddressInfo } from 'node:net';
import type { Booking } from '../src/types.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test('dashboard routes, filtering, validation, persistence and safe export', async () => {
  const { createApp } = await import('../src/app.js');
  const dir = await mkdtemp(join(tmpdir(), 'frame-test-'));
  const dataFile = join(dir, 'bookings.json');
  const app = createApp({ dataFile });
  const server = app.listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const get = (path: string) => fetch(base + path);
  const post = (body: Record<string, string>) => fetch(base + '/bookings', {method:'POST', headers:{'Content-Type':'application/x-www-form-urlencoded','HX-Request':'true'},body:new URLSearchParams(body)});
  try {
    assert.match(await (await get('/')).text(), /Overview/);
    const filtered = await (await get('/bookings?q=Olivia&fragment=1')).text();
    assert.match(filtered, /Olivia/);
    assert.doesNotMatch(filtered, /DOCTYPE|Acme/);
    assert.match(await (await get('/bookings?q=zzzzzz&fragment=1')).text(), /No bookings found/);
    assert.equal((await post({name:'', date:'bad', amount:'-1'})).status, 422);
    assert.equal((await post({name:'Test',email:'bad',date:'2026-02-31',booth:'Classic',amount:'10'})).status, 422);
    const booking = {name:'=Test <script>alert(1)</script>',email:'test@example.com',date:'2026-10-12',booth:'Classic',amount:'250.50'};
    const saved = await post(booking);
    assert.equal(saved.status, 200);
    const html = await (await get('/bookings?q=%3DTest&fragment=1')).text();
    assert.match(html, /&lt;script&gt;/);
    assert.doesNotMatch(html, /<script>alert/);
    const csv = await (await get('/export.csv')).text();
    assert.match(csv, /"'=Test/);
    const { readFile } = await import('node:fs/promises');
    assert.ok(JSON.parse(await readFile(dataFile, 'utf8')).some((b: Booking) => b.name === booking.name && b.amount === 250.5));
    assert.equal((await get('/missing')).status, 404);
  } finally { await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve())); await rm(dir,{recursive:true,force:true}); }
});
