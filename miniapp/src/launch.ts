import { launchScan, Scan } from './core'
let pending: Record<string,unknown> | undefined
export function captureLaunch(query?:Record<string,unknown>) { if(query && Object.keys(query).length) pending=query }
export function takeLaunch(origin:string):Scan|null { if(!pending)return null;const query=pending;pending=undefined;return launchScan(query,origin) }
