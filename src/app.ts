import express from 'express';
import type { ErrorRequestHandler, Request, RequestHandler } from 'express';
import type { BoothName } from './types.js';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { createStore, booths } from './store.js';

function isBoothName(value: unknown): value is BoothName {
  return booths.some(booth => booth.name === value);
}

// Both src/ and compiled dist/ sit directly under the project root.
const root = fileURLToPath(new URL('../', import.meta.url));
export interface AppOptions { dataFile?: string; }

export function createApp({ dataFile = join(root, 'data/bookings.json') }: AppOptions = {}) {
  const app = express();
  const store = createStore(dataFile);
  app.disable('x-powered-by');
  app.set('view engine', 'ejs'); app.set('views', join(root, 'views'));
  app.use(express.urlencoded({ extended: false, limit: '12kb' }));
  app.use((req, res, next) => {
    res.set('X-Content-Type-Options', 'nosniff');
    res.set('X-Frame-Options', 'DENY');
    if (req.method === 'POST' && req.get('origin') && req.get('origin') !== `${req.protocol}://${req.get('host')}`) return res.sendStatus(403);
    next();
  });
  app.use('/assets', express.static(join(root, 'public')));
  app.get('/vendor/htmx.js', (_, res) => res.sendFile(join(root, 'node_modules/htmx.org/dist/htmx.min.js')));
  app.get('/vendor/alpine.js', (_, res) => res.sendFile(join(root, 'node_modules/alpinejs/dist/cdn.min.js')));
  const money = (value: number) => new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 }).format(value);
  const date = (value: string) => new Date(value + 'T12:00:00').toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
  const selected = (req: Request) => { const q = String(req.query.q || '').slice(0, 100); const status = String(req.query.status || 'All'); return { q, status, bookings: store.all().filter(b => `${b.name} ${b.email} ${b.booth}`.toLowerCase().includes(q.toLowerCase()) && (status === 'All' || b.status === status)) }; };
  const locals = (req: Request) => ({ ...selected(req), all: store.all(), booths, money, date, page: req.path === '/booths' ? 'booths' : req.path === '/bookings' ? 'bookings' : 'overview' });
  app.get(['/', '/bookings', '/booths'], (req, res) => res.render(req.query.fragment === '1' ? 'partials/bookings' : 'index', locals(req)));
  const createBooking: RequestHandler<Record<string, never>, string, Record<string, unknown>> = (req, res) => {
    const { name, email, date: eventDate, booth, amount } = req.body;
    const validDate = typeof eventDate === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(eventDate) && !Number.isNaN(Date.parse(eventDate)) && new Date(eventDate).toISOString().slice(0, 10) === eventDate;
    if (typeof name !== 'string' || !name.trim() || name.length > 100 || typeof email !== 'string' || email.length > 200 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) || !validDate || !isBoothName(booth) || typeof amount !== 'string' || !/^\d+(\.\d{1,2})?$/.test(amount) || Number(amount) > 100000) return res.status(422).send('<p class="alert alert-error form-error" role="alert">Please enter an event name, valid email and date, a booth, and an amount between $0 and $100,000 (up to two decimal places).</p>');
    store.add({ name: name.trim(), email: email.trim(), date: eventDate, booth, amount: Number(amount) });
    if (req.get('HX-Request')) return res.set('HX-Redirect', '/bookings').send('Booking created');
    res.redirect(303, '/bookings');
  };
  app.post('/bookings', createBooking);
  app.get('/export.csv', (req, res) => {
    const cell = (value: string | number) => '"' + String(value).replace(/^[=+@\-\t\r]/, "'$&").replaceAll('"', '""') + '"';
    const rows = selected(req).bookings.map(b => [b.name, b.email, b.date, b.booth, b.status, b.amount].map(cell).join(','));
    res.attachment('frame-bookings.csv').type('text/csv').send(['Event,Email,Date,Booth,Status,Amount', ...rows].join('\r\n'));
  });
  app.use((_, res) => res.status(404).send('Page not found. <a href="/">Return to dashboard</a>'));
  const onError: ErrorRequestHandler = (error: unknown, _req, res, _next) => {
    console.error(error instanceof Error ? error.message : String(error));
    res.status(500).send('Unable to complete the request. Please try again.');
  };
  app.use(onError);
  return app;
}
