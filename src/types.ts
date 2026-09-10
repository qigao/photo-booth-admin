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


export type Role = 'admin' | 'viewer';
export interface Workspace { id: string; name: string; }
export interface User {
  id: string;
  email: string;
  workspaceId: string;
  workspaceName: string;
  role: Role;
  mustChangePassword?: number;
}
export interface UserCredential extends User { passwordHash: string; }
export interface Session { tokenHash: string; csrf: string; expiresAt: number; user: User | null; }
export interface AuditEntry { id: number; actorId: string; action: string; target: string; outcome: string; createdAt: number; }
