export type BoothName = 'Classic' | 'Mirror' | '360 Studio' | 'Mini';
export type BookingStatus = 'Confirmed' | 'Pending' | 'Completed';

export interface BookingInput {
  name: string;
  email: string;
  date: string;
  booth: BoothName;
  amount: number;
}

export interface Booking extends BookingInput {
  id: string;
  status: BookingStatus;
}

export interface Booth {
  name: BoothName;
  description: string;
  location: string;
  status: 'In use' | 'Available';
  sessions: number;
  color: 'peach' | 'lavender' | 'mint' | 'yellow';
}

export interface BookingStore {
  all(): Booking[];
  add(input: BookingInput): Booking;
}
