import type { Express } from 'express';
import { currentUser, requireAdmin } from './auth.js';
import type { PlatformStore } from './store.js';
import { RegistryError } from './devices/types.js';
import type { PhotoSigner } from './order-photos.js';
export function installOrderRoutes(app: Express,store: PlatformStore,signPhoto?: PhotoSigner) {
  app.get('/booths',(_req,res)=>res.redirect(303,'/photos'));
  app.post('/bookings',requireAdmin,(_req,res)=>res.status(405).set('Allow','GET').send('Orders are reported through MQTT.'));
  app.get(['/bookings','/photos','/bookings/:orderId'],(req,res,next)=>{
    try {
      const workspaceId=currentUser(res).workspaceId;
      const selected=req.params.orderId ? store.orders.get(workspaceId,String(req.params.orderId)) : null;
      const mode=req.path==='/photos' || (selected && req.query.origin==='photos')?'photos':'bookings';
      const result=store.orders.list(workspaceId,{...req.query,photosOnly:mode==='photos'});
      const pageUrl=(page:number)=>`${mode==='photos'?'/photos':'/bookings'}?${new URLSearchParams({from:result.filters.from,to:result.filters.to,source:result.filters.source,currency:result.filters.currency,deviceId:result.filters.deviceId,q:result.q,page:String(page)})}`;
      const returnUrl=pageUrl(result.page);
      res.render(req.query.fragment==='1'?'orders/table':'orders/page',{result,selected,mode,pageUrl,photosConfigured:!!signPhoto,returnUrl});
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
  app.get('/bookings/:orderId/photos/:index',async(req,res,next)=>{
    try {
      const order=store.orders.get(currentUser(res).workspaceId,req.params.orderId);
      if(!/^(0|[1-9][0-9]?)$/.test(req.params.index)||!order.photos[Number(req.params.index)]) throw new RegistryError(404,'Photo not found');
      if(!signPhoto) throw new RegistryError(503,'Photo access is not configured.');
      const prefix=`${currentUser(res).workspaceId}/${order.deviceId}/${order.orderId}/`;
      const key=order.photos[Number(req.params.index)];
      if(!key.startsWith(prefix)) throw new RegistryError(403,'Photo does not belong to this order');
      let url: string;
      try { url=await signPhoto(key); } catch { throw new RegistryError(503,'Photo access is temporarily unavailable.'); }
      if(new URL(url).protocol!=='https:') throw new RegistryError(503,'Photo access is temporarily unavailable.');
      res.set('Referrer-Policy','no-referrer').redirect(303,url);
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
  app.get('/export.csv',(req,res,next)=>{
    try {
      const result=store.orders.list(currentUser(res).workspaceId,{...req.query,photosOnly:req.query.origin==='photos'});
      const cell=(value:unknown)=>'"'+String(value).replace(/^[=+@\-\t\r]/,"'$&").replaceAll('"','""')+'"';
      const rows=result.rows.map(row=>[row.orderId,row.deviceId,row.serial,row.photoCount,(row.amountMinor/100).toFixed(2),row.currency,new Date(row.paidAt).toISOString(),row.source].map(cell).join(','));
      res.attachment('orders-page.csv').type('text/csv').send(['Order ID,Machine ID,Serial,Photo count,Payment amount,Currency,Paid at UTC,Source',...rows].join('\r\n'));
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
}
