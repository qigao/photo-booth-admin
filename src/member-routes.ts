import type { Express, Request, Response } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import type { Role } from './permissions.js';
import type { PlatformStore } from './store.js';

export const memberRoles: {value:Exclude<Role,'legacy_viewer'>;label:string}[] = [
  {value:'owner',label:'Dealer owner'}, {value:'manager',label:'Location manager'},
  {value:'operations',label:'Operations'}, {value:'finance',label:'Finance'},
  {value:'clerk',label:'Clerk'}, {value:'viewer',label:'Read only'},
  {value:'refund_approver',label:'Refund approver'},
];
export function memberInput(body: Record<string,unknown>) {
  const role=memberRoles.find(r=>r.value===body.role)?.value;
  if(!role)throw new Error('Choose a role');
  if(!['workspace','locations'].includes(String(body.scope)))throw new Error('Choose a data scope');
  const values=body.locationId===undefined?[]:Array.isArray(body.locationId)?body.locationId:[body.locationId];
  if(values.some(v=>typeof v!=='string'))throw new Error('Choose valid locations');
  return {role,locationIds:body.scope==='workspace'?null:values as string[]};
}
export function installMemberRoutes(app:Express,store:PlatformStore) {
  const permit=requirePermission(store,'member.manage','workspace');
  const render=(res:Response,error:string|null=null,invitationLink:string|null=null)=>res.render('members',{members:store.memberDirectory(currentUser(res)),locations:store.devices.locations(currentUser(res).workspaceId),roles:memberRoles,error,invitationLink,invitations:store.invitations.list(currentUser(res))});
  app.get('/members',permit,(_req,res)=>render(res));
  app.post('/members/invitations',permit,(req,res)=>{
    try{
      const actor=currentUser(res);
      if(!store.consumeLimit(`invite-create:${actor.id}`,30,60_000)){res.status(429);render(res,'Too many invitations. Try again later.');return;}
      const invitation=store.invitations.create(actor,{email:String(req.body?.email??''),...memberInput(req.body??{})});
      res.set('Referrer-Policy','no-referrer');
      render(res,null,`/join/${invitation.token}`);
    }catch(error){res.status(422);render(res,error instanceof Error?error.message:'Unable to invite member');}
  });
  const mutate=(operation:(req:Request,res:Response)=>void)=>(req:Request,res:Response)=>{
    try{operation(req,res);res.redirect(303,'/members');}
    catch(error){res.status(422);render(res,error instanceof Error?error.message:'Unable to update member');}
  };
  app.post('/members/:id',permit,mutate((req,res)=>{
    const input=memberInput(req.body??{});
    const method=req.body?.operation==='add-grant'?'addGrant':'setMember';
    store.memberships[method](currentUser(res),String(req.params.id),input.role,input.locationIds);
  }));
  app.post('/members/:id/disable',permit,mutate((req,res)=>{
    if(req.body?.confirm!=='disable')throw new Error('Confirm member deactivation');
    store.memberships.disable(currentUser(res),String(req.params.id));
  }));
  app.post('/members/invitations/:id/revoke',permit,mutate((req,res)=>{
    if(req.body?.confirm!=='revoke')throw new Error('Confirm invitation revocation');
    store.invitations.revoke(currentUser(res),String(req.params.id));
  }));
}
