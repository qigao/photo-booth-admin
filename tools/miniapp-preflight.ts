import { isIP } from 'node:net';
import { createPrivateKey, createPublicKey } from 'node:crypto';

function hasAlipayKeys(env: NodeJS.ProcessEnv): boolean {
  const privateKey = env.FRAME_ALIPAY_PRIVATE_KEY?.replace(/\\n/g, '\n').trim();
  const publicKey = env.FRAME_ALIPAY_PUBLIC_KEY?.replace(/\\n/g, '\n').trim();
  if (!privateKey || !publicKey) return false;
  try {
    const privatePem = privateKey.includes('-----BEGIN') ? privateKey : `-----BEGIN PRIVATE KEY-----\n${privateKey}\n-----END PRIVATE KEY-----`;
    const publicPem = publicKey.includes('-----BEGIN') ? publicKey : `-----BEGIN PUBLIC KEY-----\n${publicKey}\n-----END PUBLIC KEY-----`;
    return createPrivateKey(privatePem).asymmetricKeyType === 'rsa' &&
      createPublicKey(publicPem).asymmetricKeyType === 'rsa';
  } catch {
    return false;
  }
}

/** Static configuration checks only: never contact platforms or expose credential values. */
export function miniappPreflight(env: NodeJS.ProcessEnv) {
  const checks: { id: string; ok: boolean; message: string }[] = [];
  const origin = (id: string): string | undefined => {
    try {
      const raw = env[id] ?? '';
      const url = new URL(raw);
      const host = url.hostname;
      if ((raw !== url.origin && raw !== `${url.origin}/`) || url.protocol !== 'https:' || url.username || url.password ||
        url.search || url.hash || url.pathname !== '/' || url.port ||
        !host.includes('.') || host.endsWith('.') || isIP(host) || host.includes(':') ||
        /\.(localhost|local|internal|test|invalid)$/.test(host)) throw new Error();
      checks.push({ id, ok: true, message: 'HTTPS domain configured; platform registration still requires verification.' });
      return url.origin;
    } catch {
      checks.push({ id, ok: false, message: 'Set an HTTPS DNS origin with no credentials, custom port, path, query or fragment.' });
      return undefined;
    }
  };
  const server = origin('FRAME_PUBLIC_ORIGIN');
  const client = origin('FRAME_MINIAPP_API_ORIGIN');
  const photos = origin('FRAME_MINIAPP_PHOTO_ORIGIN');
  checks.push({ id: 'matching_api_origin', ok: Boolean(server && client && server === client),
    message: 'Client API origin must match the public origin used by customer QR links.' });
  for (const provider of ['wechat', 'alipay'] as const) {
    const id = env[provider === 'wechat' ? 'FRAME_WECHAT_APP_ID' : 'FRAME_ALIPAY_APP_ID']?.trim() ?? '';
    const placeholder = !id || /tourist|example|placeholder|your|change.?me/i.test(id);
    const credentials = provider === 'wechat' ? Boolean(env.FRAME_WECHAT_APP_SECRET?.trim()) : hasAlipayKeys(env);
    checks.push({ id: `${provider}_login`, ok: !placeholder && credentials,
      message: 'Set the registered AppID and server credentials; Alipay requires parseable RSA keys. Credential validity must be tested with the platform.' });
  }
  return {
    configurationValid: checks.every(check => check.ok),
    releaseVerified: false as const,
    checks,
    domains: { request: client ? [client] : [], photos: photos ? [photos] : [] },
    manualChecks: [
      'Match both developer-tool AppIDs to the server configuration and rebuild using the checked API origin.',
      'Register request and actual signed-photo domains in both platform consoles; verify on physical devices.',
      'Verify login, logout, album recovery, private photo expiry and account linking on both platforms.',
      'Verify QR cold/hot launch, claim cancellation, simulated payment and same-dealer print confirmation.',
      'Record native accessibility and network-failure acceptance; resolve development dependency audit findings.',
      'Payments remain simulated. Complete each platform review and publishing separately; this command uploads nothing.',
    ],
  };
}
