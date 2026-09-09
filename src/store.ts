import { existsSync, mkdirSync, readFileSync, writeFileSync, renameSync } from 'node:fs';
import { dirname } from 'node:path';
import { randomUUID } from 'node:crypto';
import type { Booking, BookingInput, BookingStatus, BookingStore, Booth } from './types.js';

export const booths: Booth[] = [
  { name: 'Classic', description: 'The original crowd favorite', location: 'The Glasshouse', status: 'In use', sessions: 184, color: 'peach' },
  { name: 'Mirror', description: 'A little reflection, a lot of magic', location: 'Studio · Ready to go', status: 'Available', sessions: 126, color: 'lavender' },
  { name: '360 Studio', description: 'Every angle. Every moment.', location: 'Acme headquarters', status: 'In use', sessions: 98, color: 'mint' },
  { name: 'Mini', description: 'Small footprint, big memories', location: 'Studio · Ready to go', status: 'Available', sessions: 72, color: 'yellow' },
];
const names = ['Olivia & James', 'Acme Summer Social', 'Sophie’s 30th', 'The Sunday Club', 'Emma & Noah', 'Northstar Launch', 'Lily’s Graduation', 'Studio Open House'];
export function createStore(file: string): BookingStore {
  let bookings: Booking[] = existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) as Booking[] : names.map((name, i) => ({
    id: randomUUID(), name, email: `hello${i + 1}@example.com`, date: `2026-09-${String(9 + i * 2).padStart(2, '0')}`,
    booth: booths[i % 4].name, amount: [650, 1200, 450, 580, 850, 1400, 390, 520][i], status: (['Confirmed', 'Confirmed', 'Pending', 'Completed'] satisfies BookingStatus[])[i % 4],
  }));
  function save() { mkdirSync(dirname(file), { recursive: true }); writeFileSync(file + '.tmp', JSON.stringify(bookings, null, 2)); renameSync(file + '.tmp', file); }
  if (!existsSync(file)) save();
  return { all: () => [...bookings], add(input: BookingInput) { const booking: Booking = { ...input, id: randomUUID(), status: 'Pending' }; const previous = bookings; bookings = [booking, ...bookings]; try { save(); } catch (error) { bookings = previous; throw error; } return booking; } };
}
