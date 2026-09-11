import assert from 'node:assert/strict';
import { generateKeyPairSync, sign, verify } from 'node:crypto';
import test from 'node:test';
import { configuredMiniappAuth, MiniappAuthError } from '../src/miniapp-auth.js';

const keys = generateKeyPairSync('rsa', { modulusLength: 2048 });
const env = {
  FRAME_WECHAT_APP_ID: 'wx-server-app', FRAME_WECHAT_APP_SECRET: 'private-secret',
  FRAME_ALIPAY_APP_ID: 'ali-server-app',
  FRAME_ALIPAY_PRIVATE_KEY: keys.privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
  FRAME_ALIPAY_PUBLIC_KEY: keys.publicKey.export({ type: 'spki', format: 'pem' }).toString(),
};
const reply = (value: unknown) => new Response(JSON.stringify(value));
const denied = (status: number) => (error: unknown) => {
  assert.ok(error instanceof MiniappAuthError);
  assert.equal(error.status, status);
  assert.doesNotMatch(JSON.stringify(error), /private-secret|session_key|access_token|BEGIN|sensitive/);
  return true;
};
function signedReply(value: unknown, tamper = false): Response {
  const raw = JSON.stringify(value);
  const signature = sign('RSA-SHA256', Buffer.from(raw), keys.privateKey).toString('base64');
  return new Response(`{"alipay_system_oauth_token_response":${tamper ? raw.replace('verified-user', 'attacker') : raw},"sign":"${signature}"}`);
}

test('missing adapter configuration fails closed without contacting a provider', async () => {
  const auth = configuredMiniappAuth({ env: {}, fetch: async () => { throw new Error('must not contact'); } });
  for (const provider of ['wechat', 'alipay'] as const) {
    assert.equal(auth.configured(provider), false);
    await assert.rejects(auth.exchange(provider, 'login-code'), denied(503));
  }
});

test('WeChat exchanges a code at the fixed endpoint and returns only verified identity', async () => {
  const auth = configuredMiniappAuth({ env, fetch: async (input, init) => {
    const url = new URL(String(input));
    assert.equal(url.origin + url.pathname, 'https://api.weixin.qq.com/sns/jscode2session');
    assert.equal(url.searchParams.get('appid'), 'wx-server-app');
    assert.equal(url.searchParams.get('js_code'), 'client-login-code');
    assert.equal(url.searchParams.get('secret'), 'private-secret');
    assert.equal(init?.redirect, 'error');
    return reply({ openid: 'verified-openid', session_key: 'sensitive', unionid: 'not-an-account-key' });
  } });
  assert.deepEqual(await auth.exchange('wechat', 'client-login-code'), {
    provider: 'wechat', appId: 'wx-server-app', subject: 'verified-openid',
  });
});

test('Alipay sends a cryptographically signed code exchange and verifies the response', async () => {
  const auth = configuredMiniappAuth({ env, fetch: async (input, init) => {
    assert.equal(String(input), 'https://openapi.alipay.com/gateway.do');
    assert.equal(init?.method, 'POST');
    const body = new URLSearchParams(String(init?.body));
    assert.equal(body.get('method'), 'alipay.system.oauth.token');
    assert.equal(body.get('grant_type'), 'authorization_code');
    assert.equal(body.get('code'), 'client-login-code');
    assert.equal(body.get('app_id'), 'ali-server-app');
    const signature = body.get('sign')!;
    body.delete('sign');
    const content = [...body.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([k, v]) => `${k}=${v}`).join('&');
    assert.equal(verify('RSA-SHA256', Buffer.from(content), keys.publicKey, Buffer.from(signature, 'base64')), true);
    return signedReply({ access_token: 'sensitive', user_id: 'verified-user', expires_in: 3600 });
  } });
  assert.deepEqual(await auth.exchange('alipay', 'client-login-code'), {
    provider: 'alipay', appId: 'ali-server-app', subject: 'verified-user',
  });
});

test('Alipay rejects tampered and unsigned identities', async () => {
  for (const response of [signedReply({ user_id: 'verified-user' }, true), reply({ alipay_system_oauth_token_response: { user_id: 'attacker' } })]) {
    await assert.rejects(configuredMiniappAuth({ env, fetch: async () => response }).exchange('alipay', 'code'), denied(503));
  }
});

test('malformed and unsuccessful upstream replies never create identities or expose upstream errors', async () => {
  for (const response of [reply(null), reply({}), new Response('sensitive'), new Response('sensitive', { status: 500 }), reply({ openid: 123 }), reply({ openid: 'x', errcode: 'oops' })]) {
    await assert.rejects(configuredMiniappAuth({ env, fetch: async () => response }).exchange('wechat', 'code'), denied(503));
  }
  await assert.rejects(configuredMiniappAuth({ env, fetch: async () => reply({ errcode: 40029, errmsg: 'sensitive' }) }).exchange('wechat', 'code'), denied(401));
  for (const value of [{}, { user_id: 123 }, { code: '40002', sub_msg: 'sensitive' }]) {
    await assert.rejects(configuredMiniappAuth({ env, fetch: async () => signedReply(value) }).exchange('alipay', 'code'), denied(value.code ? 401 : 503));
  }
});

test('timeouts, excessive bodies, invalid codes and raw network errors fail safely', async () => {
  const stuck = configuredMiniappAuth({ env, timeoutMs: 10, fetch: async () => new Promise(() => {}) });
  await assert.rejects(stuck.exchange('wechat', 'code'), denied(503));
  await assert.rejects(configuredMiniappAuth({ env, fetch: async () => new Response('x'.repeat(65_537)) }).exchange('wechat', 'code'), denied(503));
  await assert.rejects(configuredMiniappAuth({ env, fetch: async () => { throw new Error('sensitive private-secret'); } }).exchange('wechat', 'code'), denied(503));
  for (const code of ['', 'x'.repeat(2049), 'contains whitespace', 'line\nbreak']) {
    await assert.rejects(stuck.exchange('wechat', code), denied(400));
  }
});

test('invalid Alipay keys disable login and stalled response bodies hit the total deadline', async () => {
  const broken = configuredMiniappAuth({ env: { ...env, FRAME_ALIPAY_PRIVATE_KEY: 'sensitive invalid key' } });
  assert.equal(broken.configured('alipay'), false);
  await assert.rejects(broken.exchange('alipay', 'code'), denied(503));
  for (const provider of ['wechat', 'alipay'] as const) {
    const auth = configuredMiniappAuth({ env, timeoutMs: 10, fetch: async () => new Response(new ReadableStream({ start(controller) {
      controller.enqueue(new TextEncoder().encode('{'));
    } })) });
    await assert.rejects(auth.exchange(provider, 'code'), denied(503));
    await assert.rejects(configuredMiniappAuth({ env, fetch: async () => new Response('x', { headers: { 'content-length': '9999999' } }) }).exchange(provider, 'code'), denied(503));
  }
});
