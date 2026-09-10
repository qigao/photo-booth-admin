import type { Booth } from './types.js';

export const booths: Booth[] = [
  { name: 'Classic', description: 'The original crowd favorite', location: 'The Glasshouse', status: 'In use', sessions: 184, color: 'peach' },
  { name: 'Mirror', description: 'A little reflection, a lot of magic', location: 'Studio · Ready to go', status: 'Available', sessions: 126, color: 'lavender' },
  { name: '360 Studio', description: 'Every angle. Every moment.', location: 'Acme headquarters', status: 'In use', sessions: 98, color: 'mint' },
  { name: 'Mini', description: 'Small footprint, big memories', location: 'Studio · Ready to go', status: 'Available', sessions: 72, color: 'yellow' },
];
