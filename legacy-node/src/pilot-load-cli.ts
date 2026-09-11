import { runPilotLoad } from './pilot-load.js';
const [directory,devices,orders,rate,...extra]=process.argv.slice(2);
try {
  if(!directory||!devices||!orders||!rate||extra.length)throw new Error('Usage: pilot:load <new-directory> <devices> <orders> <orders-per-second>');
  console.log(JSON.stringify(await runPilotLoad({directory,devices:Number(devices),orders:Number(orders),ratePerSecond:Number(rate)})));
}catch{
  console.error('Pilot rehearsal failed. Use a new directory and explicit valid workload; incomplete artifacts remain for inspection. No acceptance report was produced.');
  process.exitCode=1;
}
