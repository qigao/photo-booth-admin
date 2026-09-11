import type { Express, Request, Response } from 'express';
import { currentUser, hashPassword } from './auth.js';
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
interface MemberCreationDraft {email:string;role:string;scope:string;locationIds:string[]}
export function installMemberRoutes(app:Express,store:PlatformStore) {
  const permit=requirePermission(store,'member.manage','workspace');
  const render=(res:Response,error:string|null=null,creation:MemberCreationDraft|null=null)=>res.render('members',{members:store.memberDirectory(currentUser(res)),locations:store.devices.locations(currentUser(res).workspaceId),roles:memberRoles,error,creation});
  app.get('/members',permit,(_req,res)=>render(res));
  app.post('/members',permit,async(req,res)=>{
    const body=req.body??{};
    const creation:MemberCreationDraft={email:typeof body.email==='string'?body.email.slice(0,200):'',role:memberRoles.find(r=>r.value===body.role)?.value??'viewer',scope:body.scope==='workspace'?'workspace':'locations',locationIds:(Array.isArray(body.locationId)?body.locationId:[body.locationId]).filter((id:unknown):id is string=>typeof id==='string').slice(0,1000)};
    try{
      const actor=currentUser(res);
      if(!store.consumeLimit(`member-create:${actor.id}`,30,60_000)){res.status(429);render(res,'Too many accounts. Try again later.',creation);return;}
      const password=req.body?.password;
      if(typeof password!=='string'||password!==req.body?.confirmation)throw new Error('Passwords do not match');
      const input=memberInput(req.body??{});
      store.createMember(actor,{email:String(req.body?.email??''),passwordHash:await hashPassword(password),...input});
      res.redirect(303,'/members');
    }catch(error){res.status(422);render(res,error instanceof Error?error.message:'Unable to create member',creation);}
  });
  const mutate=(operation:(req:Request,res:Response)=>void)=>(req:Request,res:Response)=>{
    try{operation(req,res);if(!res.headersSent)res.redirect(303,'/members');}
    catch(error){res.status(422);render(res,error instanceof Error?error.message:'Unable to update member');}
  };
  app.post('/members/:id',permit,mutate((req,res)=>{
    if(req.params.id==='invitations'){res.status(404).send('Not found');return;}
    const input=memberInput(req.body??{});
    const method=req.body?.operation==='add-grant'?'addGrant':'setMember';
    store.memberships[method](currentUser(res),String(req.params.id),input.role,input.locationIds);
  }));
  app.post('/members/:id/disable',permit,mutate((req,res)=>{
    if(req.body?.confirm!=='disable')throw new Error('Confirm member deactivation');
    store.memberships.disable(currentUser(res),String(req.params.id));
  }));
}
