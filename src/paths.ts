import { fileURLToPath } from 'node:url';
import { join, resolve } from 'node:path';

// src/ and compiled dist/ are siblings of views/, public/ and data/.
export const root = fileURLToPath(new URL('../', import.meta.url));
export const databaseFile = () => process.env.FRAME_DATABASE ? resolve(process.env.FRAME_DATABASE) : join(root, 'data/admin.sqlite');
