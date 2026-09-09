import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('all admin pages share navigation icons, active link, mobile toggle and sign out', async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Studio');
  const user = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const session = store.createSession(user.id);
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  try {
    const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    for (const path of ['/', '/bookings', '/booths', '/devices', '/locations', '/audit']) {
      const response = await fetch(base + path, { headers: { Cookie: `frame_session=${session.token}` } });
      assert.equal(response.status, 200);
      const html = await response.text();
      const sidebar = html.match(/<aside[\s\S]*?<\/aside>/)?.[0];
      assert.ok(sidebar, `${path} needs the shared sidebar`);
      for (const href of ['/devices', '/locations', '/audit']) {
        const link = sidebar.match(new RegExp(`<a[^>]+href="${href}"[^>]*>[\\s\\S]*?<\\/a>`))?.[0];
        assert.ok(link?.includes('<svg'), `${path}: ${href} needs an icon`);
      }
      assert.match(sidebar, new RegExp(`href="${path}" aria-current="page"`));
      assert.match(html, /aria-controls="main-navigation"/);
      assert.match(html, /action="\/logout"/);
      assert.match(html, /src="\/vendor\/alpine.js"/);
    }
  } finally {
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});
