import type { Booking, BookingInput, BoothName } from './types.js';

export function isBoothName(value: unknown): value is BoothName {
  return typeof value === 'string' && ['Classic', 'Mirror', '360 Studio', 'Mini'].includes(value);
}

export function parseBooking(input: Record<string, unknown>): BookingInput | null {
  const { name, email, date, booth, amount } = input;
  const validDate = typeof date === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(date)
    && !Number.isNaN(Date.parse(date)) && new Date(date).toISOString().slice(0, 10) === date;
  const value = typeof amount === 'number' ? String(amount) : amount;
  if (typeof name !== 'string' || !name.trim() || name.length > 100
    || typeof email !== 'string' || email.length > 200 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)
    || !validDate || !isBoothName(booth) || typeof value !== 'string'
    || !/^\d+(\.\d{1,2})?$/.test(value) || Number(value) > 100000) return null;
  return { name: name.trim(), email: email.trim(), date, booth, amount: Number(value) };
}

export function parseLegacyBookings(value: unknown): Booking[] {
  if (!Array.isArray(value)) throw new Error('Legacy file must contain an array of bookings');
  return value.map((row: unknown) => {
    if (!row || typeof row !== 'object') throw new Error('Invalid legacy booking');
    const record = row as Record<string, unknown>;
    const input = parseBooking(record);
    if (!input || typeof record.id !== 'string' || !record.id || record.id.length > 100
      || !['Confirmed', 'Pending', 'Completed'].includes(String(record.status))) throw new Error('Invalid legacy booking');
    return { ...input, id: record.id, status: record.status as Booking['status'] };
  });
}
