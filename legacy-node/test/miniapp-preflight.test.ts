import assert from 'node:assert/strict';
import { generateKeyPairSync } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';
import { miniappPreflight } from '../src/miniapp-preflight.js';

const keys = generateKeyPairSync('rsa', { modulusLength: 2048 });
const configured = (): NodeJS.ProcessEnv => ({
  FRAME_PUBLIC_ORIGIN: 'https://photos.example.com',
  FRAME_MINIAPP_API_ORIGIN: 'https://photos.example.com',
  FRAME_MINIAPP_PHOTO_ORIGIN: 'https://files.example.com',
  FRAME_WECHAT_APP_ID: 'wx1234567890abcdef', FRAME_WECHAT_APP_SECRET: 'private-test-secret',
  FRAME_ALIPAY_APP_ID: '2026000000000000',
  FRAME_ALIPAY_PRIVATE_KEY: keys.privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
  FRAME_ALIPAY_PUBLIC_KEY: keys.publicKey.export({ type: 'spki', format: 'pem' }).toString(),
});

test('preflight reports configuration only, never native acceptance or secrets', () => {
  assert.equal(miniappPreflight({}).configurationValid, false);
  const env = configured(), report = miniappPreflight(env);
  assert.equal(report.configurationValid, true);
  assert.equal(report.releaseVerified, false);
  assert.deepEqual(report.domains, { request: ['https://photos.example.com'], photos: ['https://files.example.com'] });
  assert.ok(report.manualChecks.length > 0);
  const text = JSON.stringify(report);
  for (const name of ['FRAME_WECHAT_APP_SECRET', 'FRAME_ALIPAY_PRIVATE_KEY', 'FRAME_ALIPAY_PUBLIC_KEY']) {
    assert.ok(!text.includes(env[name]!));
  }
});

test('preflight rejects unsafe origins, mismatches, placeholders and invalid keys without reflecting input', () => {
  for (const origin of ['http://photos.example.com', 'https://private-test-secret@photos.example.com',
    'https://photos.example.com/path', 'https://photos.example.com/path/..', 'https://photos.example.com/?secret=private-test-secret',
    'https://localhost', 'https://127.0.0.1', 'https://[::1]', 'https://10.0.0.1']) {
    const report = miniappPreflight({ ...configured(), FRAME_MINIAPP_API_ORIGIN: origin });
    assert.equal(report.configurationValid, false, origin);
    assert.ok(!JSON.stringify(report).includes('private-test-secret'));
  }
  for (const patch of [{ FRAME_MINIAPP_API_ORIGIN: 'https://other.example.com' },
    { FRAME_WECHAT_APP_ID: 'touristappid' }, { FRAME_ALIPAY_APP_ID: 'YOUR_APP_ID' },
    { FRAME_ALIPAY_PRIVATE_KEY: 'private-test-secret' }, { FRAME_MINIAPP_PHOTO_ORIGIN: '' }]) {
    assert.equal(miniappPreflight({ ...configured(), ...patch }).configurationValid, false);
  }
});

test('CLI returns a failing exit status and a redacted JSON report for missing configuration', () => {
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('FRAME_')));
  const result = spawnSync(process.execPath, ['--import', 'tsx', 'legacy-node/src/miniapp-preflight-cli.ts'], {
    env: { ...env, FRAME_WECHAT_APP_SECRET: 'never-output-this' }, encoding: 'utf8',
  });
  assert.equal(result.status, 1);
  assert.equal(JSON.parse(result.stdout).configurationValid, false);
  assert.ok(!(result.stdout + result.stderr).includes('never-output-this'));
});
