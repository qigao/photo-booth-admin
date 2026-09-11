import { randomBytes, scrypt, timingSafeEqual } from 'node:crypto';
import type { Express, Request, Response, RequestHandler } from 'express';
import type { PlatformStore } from './store.js';
import type { Session, User } from './types.js';
import type { Permission } from './permissions.js';

const cookieName = 'frame_session';
const derive = (password: string, salt: string) => new Promise<Buffer>((resolve, reject) => {
  scrypt(password, salt, 64, { N: 32768, r: 8, p: 1, maxmem: 64 * 1024 * 1024 }, (error, result) => error ? reject(error) : resolve(result));
});

export async function hashPassword(password: string): Promise<string> {
  if (password.length < 12 || password.length > 1024) throw new Error('Password must contain 12–1024 characters');
  const salt = randomBytes(16).toString('hex');
  return `scrypt:${salt}:${(await derive(password, salt)).toString('hex')}`;
}

export async function verifyPassword(password: string, hash: string): Promise<boolean> {
  if (password.length > 1024) return false;
  const [scheme, salt, encoded] = hash.split(':');
  if (scheme !== 'scrypt' || !/^[a-f0-9]{32}$/.test(salt ?? '') || !/^[a-f0-9]{128}$/.test(encoded ?? '')) return false;
  return timingSafeEqual(await derive(password, salt), Buffer.from(encoded, 'hex'));
}

function token(req: Request): string {
  return (req.headers.cookie ?? '').split(';').map(value => value.trim()).find(value => value.startsWith(`${cookieName}=`))?.slice(cookieName.length + 1) ?? '';
}

export function currentUser(res: Response): User { return res.locals.user as User; }

export const requireAdmin: RequestHandler = (_req, res, next) => {
  if (currentUser(res).role !== 'admin') { res.status(403).send('Administrator role required.'); return; }
  next();
};

export function installAuth(app: Express, store: PlatformStore, options: { secureCookies: boolean; publicOrigin?: string }): void {
  const cookieOptions = { httpOnly: true, sameSite: 'strict' as const, secure: options.secureCookies, path: '/' };
  const setCookie = (res: Response, session: { token: string; expiresAt: number }) => res.cookie(cookieName, session.token, { ...cookieOptions, expires: new Date(session.expiresAt) });
  const sessionFor = (req: Request) => store.session(token(req));
  const validCsrf = (req: Request, session: Session | null): boolean => {
    const body: Record<string, unknown> = req.body ?? {};
    const csrf = body._csrf;
    const origin = req.get('origin');
    const allowedOrigin = options.publicOrigin ?? `${req.protocol}://${req.get('host')}`;
    return (!origin || origin === allowedOrigin) && !!session && typeof csrf === 'string'
      && /^[a-f0-9]{64}$/.test(csrf) && timingSafeEqual(Buffer.from(csrf), Buffer.from(session.csrf));
  };
  app.use((_req, res, next) => { res.set('Cache-Control', 'no-store'); next(); });

  app.get('/login', (req, res) => {
    let session = sessionFor(req);
    if (session?.user) { res.redirect(303, '/'); return; }
    if (!session) {
      if (!store.consumeLimit(`login-page:${req.ip}`, 60, 60_000)) { res.status(429).send('Too many requests. Try again in a minute.'); return; }
      const created = store.createSession(null);
      setCookie(res, created);
      session = store.session(created.token)!;
    }
    res.render('login', { csrf: session.csrf, error: null });
  });

  app.post('/login', async (req, res) => {
    const session = sessionFor(req);
    if (!validCsrf(req, session)) { res.status(403).send('Form expired. Reload the sign-in page and try again.'); return; }
    if (!store.consumeLimit(`login-attempt:${req.ip}`, 10, 15 * 60_000)) {
      res.set('Retry-After', '900').status(429).render('login', { csrf: session!.csrf, error: 'Too many sign-in attempts. Try again in 15 minutes.' }); return;
    }
    const { email, password } = (req.body ?? {}) as Record<string, unknown>;
    const credential = typeof email === 'string' && email.length <= 200 ? store.credential(email.trim()) : null;
    // Unknown users incur the same password derivation cost without disclosing account existence.
    const dummyHash = `scrypt:${'0'.repeat(32)}:${'0'.repeat(128)}`;
    const valid = await verifyPassword(typeof password === 'string' ? password : '', credential?.passwordHash ?? dummyHash);
    const created=credential && valid ? store.createVerifiedSession(credential.id,credential.passwordHash) : null;
    if (!credential || !created) {
      if (credential) store.recordAudit(credential, 'auth.login', credential.id, 'failed');
      res.status(401).render('login', { csrf: session!.csrf, error: 'Email or password is incorrect.' }); return;
    }
    store.revokeSession(token(req));
    store.recordAudit(credential, 'auth.login', credential.id, 'succeeded');
    setCookie(res, created);
    res.redirect(303, credential.mustChangePassword ? '/password' : '/');
  });

  app.all('/join/:invitation', (_req,res)=>{res.status(404).send('Not found');});

  app.use((req, res, next) => {
    const session = sessionFor(req);
    if (!session?.user) {
      if (req.get('HX-Request')) res.set('HX-Redirect', '/login').status(200).send('Session expired. Please sign in.');
      else res.redirect(303, '/login');
      return;
    }
    res.locals.user = session.user;
    res.locals.csrf = session.csrf;
    res.locals.isPlatformAdmin = store.platform.isAdmin(session.user.id);
    res.locals.memberRoleLabel = [...new Set(store.memberships.grants(session.user.id,session.user.workspaceId).map(g=>g.role==='legacy_viewer'?'Legacy read access':g.role.replaceAll('_',' ')))].join(', ');
    res.locals.can = (permission: Permission, locationId?: string) => store.can(session.user!, permission, locationId);
    res.locals.canAny = (permission: Permission) => { const scope = store.scope(session.user!, permission); return scope === null || scope.length > 0; };
    res.locals.memberships = store.memberships.memberships(session.user.id).filter(m => m.status === 'active');
    if (!['GET', 'HEAD', 'OPTIONS'].includes(req.method) && !validCsrf(req, session)) {
      res.status(403).send('Form expired or invalid. Reload the page and try again.'); return;
    }
    if(session.user.mustChangePassword && !['/password','/logout'].includes(req.path)) {
      if(req.get('HX-Request'))res.set('HX-Redirect','/password').status(200).send('Change your initial password');
      else res.redirect(303,'/password');
      return;
    }
    next();
  });

  app.get('/password', (_req,res)=>res.render('password',{error:null}));
  app.post('/password', async(req,res)=>{
    try{
      if(!store.consumeLimit(`password-change:${currentUser(res).id}`,10,15*60_000)){res.status(429).render('password',{error:'Too many attempts. Try again later.'});return;}
      const credential=store.credential(currentUser(res).email)!;
      const password=req.body?.password;
      if(typeof password!=='string'||password!==req.body?.confirmation)throw new Error('Passwords do not match');
      if(!credential.mustChangePassword && (typeof req.body?.currentPassword!=='string'||!await verifyPassword(req.body.currentPassword,credential.passwordHash)))throw new Error('Current password is incorrect');
      if(await verifyPassword(password,credential.passwordHash))throw new Error('Choose a different password');
      store.changePassword(token(req),credential.passwordHash,await hashPassword(password));
      res.redirect(303,'/');
    }catch(error){res.status(422).render('password',{error:error instanceof Error?error.message:'Unable to change password'});}
  });

  app.post('/logout', (req, res) => {
    store.recordAudit(currentUser(res), 'auth.logout', currentUser(res).id, 'succeeded');
    store.revokeSession(token(req));
    res.clearCookie(cookieName, cookieOptions);
    res.redirect(303, '/login');
  });
  app.post('/workspace', (req, res, next) => {
    try {
      store.switchWorkspace(token(req), String(req.body?.workspaceId ?? ''));
      res.redirect(303, '/');
    } catch (error) { res.status(403).send('Workspace unavailable'); }
  });
}
