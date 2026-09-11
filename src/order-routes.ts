import { Thumbnails } from './thumbnails.js';
import type { Express, Request, Response } from 'express';
import { requirePermission } from './access.js';
import { currentUser, requireAdmin } from './auth.js';
import type { PlatformStore } from './store.js';
import { RegistryError } from './devices/types.js';
import type { PhotoSigner, PhotoReader, PhotoDeleter } from './order-photos.js';
export function installOrderRoutes(app: Express,store: PlatformStore,signPhoto?: PhotoSigner, readPhoto?: PhotoReader, deletePhoto?: PhotoDeleter,cache?:Thumbnails,deleting=new Set<string>()) {
  const recheckSession=(req:Request,res:Response)=>{
    const token=(req.headers.cookie??'').split(';').map(value=>value.trim()).find(value=>value.startsWith('frame_session='))?.slice(14)??'';
    const active=store.session(token)?.user,original=currentUser(res);
    if(!active||active.mustChangePassword||active.id!==original.id||active.workspaceId!==original.workspaceId)throw new RegistryError(401,'Session expired. Please sign in.');
  };
  const thumbnails=cache??(readPhoto?new Thumbnails(readPhoto):undefined);
  app.get('/booths',(_req,res)=>res.redirect(303,'/photos'));
  app.post('/bookings',requireAdmin,(_req,res)=>res.status(405).set('Allow','GET').send('Orders are reported through MQTT.'));
  app.get(['/bookings','/photos','/bookings/:orderId'],(req,res,next)=>{
    try {
      const actor=currentUser(res),workspaceId=actor.workspaceId;
      const permission=req.path==='/photos'||req.query.origin==='photos'?'photo.view':'order.read';
      const locations=store.scope(actor,permission);
      if(locations!==null&&!locations.length)throw new RegistryError(403,'Permission required');
      const selected=req.params.orderId ? store.orders.get(workspaceId,String(req.params.orderId),locations) : null;
      const mode=req.path==='/photos' || (selected && req.query.origin==='photos')?'photos':'bookings';
      const result=store.orders.list(workspaceId,{...req.query,photosOnly:mode==='photos'},Date.now(),locations);
      if(selected&&!store.can(actor,'photo.view',selected.locationId))selected.photos=[];
      for(const row of result.rows)if(!store.can(actor,'photo.view',row.locationId))row.photos=[];
      const pageUrl=(page:number)=>`${mode==='photos'?'/photos':'/bookings'}?${new URLSearchParams({from:result.filters.from,to:result.filters.to,source:result.filters.source,currency:result.filters.currency,deviceId:result.filters.deviceId,q:result.q,page:String(page)})}`;
      const returnUrl=pageUrl(result.page);
      res.render(req.query.fragment==='1'?'orders/table':'orders/page',{result,selected,mode,pageUrl,photosConfigured:!!signPhoto,previewConfigured:!!readPhoto,deleteConfigured:!!deletePhoto,returnUrl});
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
  app.get('/bookings/:orderId/photos/:index',async(req,res,next)=>{
    try {
      if(!/^(0|[1-9][0-9]?)$/.test(String(req.params.index))) throw new RegistryError(404,'Photo not found');
      const {key}=store.orders.photo(currentUser(res).workspaceId,req.params.orderId,Number(req.params.index),false,store.scope(currentUser(res),req.path.endsWith('/preview')?'photo.view':'photo.download'));
      if(!signPhoto) throw new RegistryError(503,'Photo access is not configured.');
      let url: string;
      try { url=await signPhoto(key,store.photoDelivery.policy(currentUser(res).workspaceId).signedTTLSeconds); } catch { throw new RegistryError(503,'Photo access is temporarily unavailable.'); }
      recheckSession(req,res);
      store.orders.photo(currentUser(res).workspaceId,req.params.orderId,Number(req.params.index),false,store.scope(currentUser(res),req.path.endsWith('/preview')?'photo.view':'photo.download'));
      if(new URL(url).protocol!=='https:') throw new RegistryError(503,'Photo access is temporarily unavailable.');
      store.recordAudit(currentUser(res),'photo.download',`${req.params.orderId}:${req.params.index}`,'signed');
      res.set('Cache-Control','no-store').set('Referrer-Policy','no-referrer').redirect(303,url);
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
  app.get('/bookings/:orderId/photos/:index/thumbnail',async(req,res)=>{
    try {
      if(!/^(0|[1-9][0-9]?)$/.test(req.params.index))throw new RegistryError(404,'Photo not found');
      const user=currentUser(res),index=Number(req.params.index);
      const {key}=store.orders.photo(user.workspaceId,req.params.orderId,index,false,store.scope(user,'photo.view'));
      if(!thumbnails)throw new RegistryError(503,'Photo preview is not configured.');
      if(!store.consumeLimit(`photo-thumbnail:${user.id}`,240,60000))throw new RegistryError(429,'Too many thumbnail requests');
      const body=await thumbnails.get(key);
      recheckSession(req,res);
      store.orders.photo(user.workspaceId,req.params.orderId,index,false,store.scope(user,'photo.view'));
      store.recordAudit(user,'photo.view',`${req.params.orderId}:${index}`,'thumbnail');
      res.set({'Cache-Control':'no-store','Content-Type':'image/webp','Referrer-Policy':'no-referrer'}).send(body);
    }catch(error){res.status(error instanceof RegistryError?error.status:503).send(error instanceof RegistryError?error.message:'Thumbnail unavailable. Open the collection to view the original.');}
  });
  app.get('/bookings/:orderId/photos/:index/preview',async(req,res,next)=>{
    try {
      if(!/^(0|[1-9][0-9]?)$/.test(String(req.params.index))) throw new RegistryError(404,'Photo not found');
      const {key}=store.orders.photo(currentUser(res).workspaceId,req.params.orderId,Number(req.params.index),false,store.scope(currentUser(res),req.path.endsWith('/preview')?'photo.view':'photo.download'));
      if(!readPhoto) throw new RegistryError(503,'Photo preview is not configured.');
      if(!store.consumeLimit(`photo-preview:${currentUser(res).id}`,120,60000)) throw new RegistryError(429,'Too many photo previews');
      let photo;
      try{photo=await readPhoto(key);}catch{throw new RegistryError(503,'Photo preview unavailable. Try downloading the photo.');}
      recheckSession(req,res);
      // A deletion may have started while storage was being read.
      store.orders.photo(currentUser(res).workspaceId,req.params.orderId,Number(req.params.index),false,store.scope(currentUser(res),req.path.endsWith('/preview')?'photo.view':'photo.download'));
      store.recordAudit(currentUser(res),'photo.view',`${req.params.orderId}:${req.params.index}`,'preview');
      res.set({'Cache-Control':'no-store','Content-Type':photo.contentType,'Content-Security-Policy':"sandbox; default-src 'none'; style-src 'unsafe-inline'",'Referrer-Policy':'no-referrer','Content-Disposition':'inline'}).send(Buffer.from(photo.body));
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
  app.post('/bookings/:orderId/collection/delete',requirePermission(store,'photo.delete'),async(req,res,next)=>{
    const actor=currentUser(res),orderId=String(req.params.orderId),lock=`${actor.workspaceId}:${orderId}`;
    if(deleting.has(lock)){res.status(409).send('Photo deletion is already in progress');return;}deleting.add(lock);
    try {
      if(req.body.confirm!=='delete-collection') throw new RegistryError(422,'Confirm collection deletion');
      if(!deletePhoto) throw new RegistryError(503,'Photo deletion is not configured.');
      const order=store.orders.beginCollectionDelete(actor,orderId);
      if(order.collectionState!=='deleted') {
        try {
          for(let index=0;index<order.photos.length;index++) {
            if(order.photoStates[index]==='deleted')continue;
            const {key}=store.orders.photo(actor.workspaceId,orderId,index,true);
            await deletePhoto(key);store.orders.finishDelete(actor,orderId,index);
          }
          store.orders.finishCollectionDelete(actor,orderId);
        }catch{ /* The collection remains pending and can resume from the first unfinished photo. */ }
      }
      const query=new URLSearchParams();
      for(const name of ['from','to','source','currency','deviceId','q','origin'])if(typeof req.body[name]==='string')query.set(name,req.body[name]);
      res.redirect(303,`/bookings/${encodeURIComponent(orderId)}?${query}`);
    }catch(error){if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);}
    finally{deleting.delete(lock);}
  });
  app.post('/bookings/:orderId/photos/:index/delete',requirePermission(store,'photo.delete'),async(req,res,next)=>{
    const lock=`${currentUser(res).workspaceId}:${req.params.orderId}`;
    if(deleting.has(lock)) {res.status(409).send('Photo deletion is already in progress');return;}
    deleting.add(lock);
    try {
      if(req.body.confirm!=='delete') throw new RegistryError(422,'Confirm photo deletion');
      if(!/^(0|[1-9][0-9]?)$/.test(String(req.params.index))) throw new RegistryError(404,'Photo not found');
      if(!deletePhoto) throw new RegistryError(503,'Photo deletion is not configured.');
      const actor=currentUser(res),index=Number(req.params.index);
      const photo=store.orders.beginDelete(actor,String(req.params.orderId),index);
      if(photo.status!=='deleted') {
        try{await deletePhoto(photo.key);store.orders.finishDelete(actor,String(req.params.orderId),index);}
        catch { /* Pending tombstone blocks access and permits a safe retry after storage or DB failure. */ }
      }
      const query=new URLSearchParams();
      for(const name of ['from','to','source','currency','deviceId','q','page','origin']) if(typeof req.body[name]==='string')query.set(name,req.body[name]);
      res.redirect(303,`/bookings/${encodeURIComponent(String(req.params.orderId))}?${query}`);
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
    finally{deleting.delete(lock);}
  });
  app.get('/export.csv',requirePermission(store,'order.export'),(req,res,next)=>{
    try {
      const result=store.orders.list(currentUser(res).workspaceId,{...req.query,photosOnly:req.query.origin==='photos'},Date.now(),store.scope(currentUser(res),'order.export'));
      const cell=(value:unknown)=>'"'+String(value).replace(/^[=+@\-\t\r]/,"'$&").replaceAll('"','""')+'"';
      const rows=result.rows.map(row=>[row.orderId,row.deviceId,row.serial,row.photoCount,(row.amountMinor/100).toFixed(2),row.currency,new Date(row.paidAt).toISOString(),row.source].map(cell).join(','));
      res.attachment('orders-page.csv').type('text/csv').send(['Order ID,Machine ID,Serial,Photo count,Payment amount,Currency,Paid at UTC,Source',...rows].join('\r\n'));
    } catch(error) { if(error instanceof RegistryError) res.status(error.status).send(error.message);else next(error); }
  });
}
