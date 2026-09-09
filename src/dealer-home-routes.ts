import type { Express, Request } from 'express';
import { currentUser } from './auth.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

const metrics = ['payments','today-payments','today-refunds','refunds','orders','exceptions','settlements','readiness'] as const;
function scalarFilters(req: Request): Record<string, string> {
  const input: Record<string,string> = {};
  for (const key of ['from','to','currency','source','timezone','period','locationId','page','asOf']) {
    const value = req.query[key];
    if (value !== undefined && typeof value !== 'string') throw new RegistryError(422,`Choose one ${key} value`);
    if (typeof value === 'string') input[key] = value;
  }
  return input;
}
export function installDealerHomeRoutes(app: Express, store: PlatformStore) {
  app.get(['/dealer','/dealer/data','/dealer/details/:metric'],(req,res,next)=>{
    try {
      if(req.path==='/dealer'){res.redirect(302,'/');return;}
      const actor = currentUser(res), input = scalarFilters(req);
      res.set('Cache-Control','no-store');
      const queryFor = (filters: Record<string,unknown>) => {
        const query = new URLSearchParams();
        for (const key of ['from','to','currency','source','timezone','period','locationId']) if (typeof filters[key] === 'string' && filters[key]) query.set(key,filters[key] as string);
        if (typeof filters.asOf === 'number' || typeof filters.asOf === 'string') query.set('asOf',String(filters.asOf));
        return query;
      };
      const money = (minor:number|null|undefined,currency:string) => minor == null ? 'Unknown' : new Intl.NumberFormat('en',{style:'currency',currency}).format(minor/100);
      const percent = (ratio:number|null|undefined) => ratio == null ? 'Unknown' : `${(ratio*100).toFixed(1)}%`;
      if (req.params.metric) {
        const metric = metrics.find(value=>value===req.params.metric);
        if (!metric) throw new RegistryError(404,'Metric not found');
        if (input.page !== undefined && !/^[1-9]\d{0,5}$/.test(input.page)) throw new RegistryError(422,'Choose a valid page');
        const result = store.dealerHome.details(actor,input,metric,Number(input.page??1));
        const query = queryFor({...result.filters});
        const pageUrl = (page:number) => { const params = new URLSearchParams(query); params.set('page',String(page)); return `/dealer/details/${metric}?${params}`; };
        res.render('dealer/details',{result,money,homeUrl:`/dealer?${query}`,pageUrl});
      } else {
        const report = store.dealerHome.report(actor,input);
        if (req.path.endsWith('/data')) { res.json(report); return; }
        const detailUrl = (metric:string,locationId?:string) => {
          const query=queryFor({...report.filters});
          if(locationId)query.set('locationId',locationId);
          if(metric==='today-payments') {
            const today=new Date(report.updatedAt+(report.filters.timezone==='Asia/Shanghai'?28_800_000:0)).toISOString().slice(0,10);
            query.set('from',today);query.set('to',today);query.set('asOf',String(report.updatedAt));
          }
          return `/dealer/details/${metric}?${query}`;
        };
        res.render('dealer/home',{report,detailUrl,money,percent});
      }
    } catch(error) {
      if (error instanceof RegistryError) res.status(error.status).json({error:error.message});
      else next(error);
    }
  });
}
