import { createPrivateKey, createPublicKey } from 'node:crypto';
import { AlipaySdk } from 'alipay-sdk';

export type MiniappProvider = 'wechat' | 'alipay';
export type VerifiedMiniappIdentity = { provider: MiniappProvider; appId: string; subject: string };
export interface MiniappAuth {
  configured(provider: MiniappProvider): boolean;
  exchange(provider: MiniappProvider, code: string): Promise<VerifiedMiniappIdentity>;
}

export class MiniappAuthError extends Error {
  constructor(public readonly status: 400 | 401 | 503, public readonly code: string) {
    super(status === 400 ? 'Invalid login request' : status === 401 ? 'Platform login rejected' : 'Platform login unavailable');
    this.name = 'MiniappAuthError';
  }
}

interface AuthOptions {
  env?: NodeJS.ProcessEnv;
  fetch?: typeof globalThis.fetch;
  timeoutMs?: number;
}
const unavailable = () => new MiniappAuthError(503, 'login_unavailable');
const rejected = () => new MiniappAuthError(401, 'login_rejected');
const object = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value);
const subject = (value: unknown): value is string => typeof value === 'string' && /^[A-Za-z0-9_-]{1,256}$/.test(value);

/** Credentials and provider identity stay on the server. Test injection replaces only HTTP transport. */
export function configuredMiniappAuth(options: AuthOptions = {}): MiniappAuth {
  const env = options.env ?? process.env;
  const fetcher = options.fetch ?? globalThis.fetch;
  const timeoutMs = Math.max(1, Math.min(options.timeoutMs ?? 5000, 5000));
  const wxAppId = env.FRAME_WECHAT_APP_ID?.trim();
  const wxSecret = env.FRAME_WECHAT_APP_SECRET?.trim();
  const aliAppId = env.FRAME_ALIPAY_APP_ID?.trim();
  let alipay: AlipaySdk | undefined;
  try {
    if (aliAppId && env.FRAME_ALIPAY_PRIVATE_KEY?.trim() && env.FRAME_ALIPAY_PUBLIC_KEY?.trim()) {
      const privateText = env.FRAME_ALIPAY_PRIVATE_KEY.replace(/\\n/g, '\n').trim();
      const publicText = env.FRAME_ALIPAY_PUBLIC_KEY.replace(/\\n/g, '\n').trim();
      const privateKey = createPrivateKey(privateText.includes('-----BEGIN') ? privateText : `-----BEGIN PRIVATE KEY-----\n${privateText}\n-----END PRIVATE KEY-----`);
      const publicKey = createPublicKey(publicText.includes('-----BEGIN') ? publicText : `-----BEGIN PUBLIC KEY-----\n${publicText}\n-----END PUBLIC KEY-----`);
      if (privateKey.asymmetricKeyType !== 'rsa' || publicKey.asymmetricKeyType !== 'rsa') throw unavailable();
      alipay = new AlipaySdk({ appId: aliAppId, signType: 'RSA2', keyType: 'PKCS8',
        privateKey: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
        alipayPublicKey: publicKey.export({ type: 'spki', format: 'pem' }).toString(),
        gateway: 'https://openapi.alipay.com/gateway.do', timeout: timeoutMs, camelcase: false });
    }
  } catch { /* Invalid keys make this adapter unavailable, without exposing key/parser errors. */ }

  async function request(url: string, init: RequestInit): Promise<string> {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const operation = async () => {
      const response = await fetcher(url, { ...init, redirect: 'error', signal: controller.signal });
      if (response.status !== 200 || !response.body) throw unavailable();
      const length = response.headers.get('content-length');
      if (length && (!/^\d+$/.test(length) || Number(length) > 65_536)) throw unavailable();
      const reader = response.body.getReader();
      const chunks: Uint8Array[] = [];
      let bytes = 0;
      try {
        while (true) {
          const result = await reader.read();
          if (result.done) break;
          bytes += result.value.byteLength;
          if (bytes > 65_536) throw unavailable();
          chunks.push(result.value);
        }
      } finally { void reader.cancel().catch(() => {}); }
      return Buffer.concat(chunks).toString('utf8');
    };
    try {
      return await Promise.race([operation(), new Promise<never>((_, reject) => {
        timer = setTimeout(() => { controller.abort(); reject(unavailable()); }, timeoutMs);
      })]);
    } finally { clearTimeout(timer); controller.abort(); }
  }

  return {
    configured(provider) {
      return provider === 'wechat' ? Boolean(wxAppId && wxSecret) : provider === 'alipay' && Boolean(alipay);
    },
    async exchange(provider, code) {
      if (!this.configured(provider)) throw unavailable();
      if (typeof code !== 'string' || !/^[\x21-\x7e]{1,2048}$/.test(code)) throw new MiniappAuthError(400, 'invalid_login');
      try {
        if (provider === 'wechat') {
          // Official auth.code2Session API; session_key is deliberately discarded.
          const url = new URL('https://api.weixin.qq.com/sns/jscode2session');
          url.search = new URLSearchParams({ appid: wxAppId!, secret: wxSecret!, js_code: code, grant_type: 'authorization_code' }).toString();
          const data: unknown = JSON.parse(await request(url.toString(), { method: 'GET' }));
          if (!object(data)) throw unavailable();
          if (data.errcode !== undefined && data.errcode !== 0) {
            if (typeof data.errcode !== 'number') throw unavailable();
            if ([40029, 40163, 40226].includes(data.errcode)) throw rejected();
            throw unavailable();
          }
          if (!subject(data.openid)) throw unavailable();
          return { provider, appId: wxAppId!, subject: data.openid };
        }
        // SDK signing/verification only: own transport bounds size, total time and redirects.
        const body = alipay!.sdkExecute('alipay.system.oauth.token', { grantType: 'authorization_code', code });
        const raw = await request('https://openapi.alipay.com/gateway.do', {
          method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded', accept: 'application/json' }, body,
        });
        const envelope: unknown = JSON.parse(raw);
        if (!object(envelope) || typeof envelope.sign !== 'string' || !envelope.sign) throw unavailable();
        const responseKey = 'alipay_system_oauth_token_response';
        const data = envelope[responseKey];
        if (!object(data)) throw unavailable();
        alipay!.checkResponseSign(raw, responseKey, envelope.sign, '');
        // Ensure the exact signed JSON corresponds to the parsed identity, including duplicate-key cases.
        if (JSON.stringify(JSON.parse(alipay!.getSignStr(raw, responseKey))) !== JSON.stringify(data)) throw unavailable();
        if (data.code !== undefined && data.code !== '10000') throw rejected();
        // user_id is the persistent identity for this API; never switch between user_id/open_id.
        if (!subject(data.user_id)) throw unavailable();
        return { provider, appId: aliAppId!, subject: data.user_id };
      } catch (error) {
        if (error instanceof MiniappAuthError) throw error;
        // Do not retain upstream errors as causes: SDK errors may contain keys, codes and tokens.
        throw unavailable();
      }
    },
  };
}
