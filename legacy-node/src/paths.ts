import { fileURLToPath } from 'node:url';
import { join, resolve } from 'node:path';

// The legacy Node app is isolated under legacy-node; data remains at the
// repository root until the Go backend owns production persistence.
export const root = fileURLToPath(new URL('../../', import.meta.url));
export const legacyRoot = join(root, 'legacy-node');
export const databaseFile = () => process.env.FRAME_DATABASE ? resolve(process.env.FRAME_DATABASE) : join(root, 'data/admin.sqlite');
