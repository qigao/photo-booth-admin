(() => {
 const panel=document.querySelector<HTMLDialogElement>('#event-dialog');
 if(!panel)return;
 const detail=document.querySelector<HTMLDialogElement>('#event-message')!;
 let opener:HTMLElement|null=null,detailOpener:HTMLElement|null=null;
 const status=document.querySelector<HTMLElement>('[data-event-connection]')!;
 let generation=0,pending:AbortController|undefined,requestId='';
 const clear=()=>{generation++;pending?.abort();document.getElementById('event-content')!.replaceChildren();detail.close();};
 document.addEventListener('alpine:init',()=>{
  Alpine.data('eventDock',()=>({hidden:false,async open(link:HTMLAnchorElement,ajax:(url:string,options:object)=>Promise<unknown>){
   if(!link.closest('dialog'))opener=link;clear();panel.dataset.kind=link.dataset.eventKind!;panel.dataset.page=new URL(link.href).searchParams.get('page')??'1';
   document.getElementById('event-title')!.textContent=link.dataset.eventLabel||link.getAttribute('aria-label')||'Activity';
   document.getElementById('event-content')!.textContent='Loading…';panel.showModal();
   const current=generation;requestId=crypto.randomUUID();pending=new AbortController();
   const url=new URL(link.href);url.searchParams.set('_event',requestId);
   try{await ajax(url.toString(),{target:'event-content',focus:false,headers:{'X-Event-Request':requestId}});}
   catch(error){if(current===generation&&panel.open){document.getElementById('event-content')!.textContent='Unable to load messages. Close and reopen to retry.';}}
  }}));
 });
 document.addEventListener('ajax:send',event=>{
  if(!(event.target as HTMLElement).closest('[data-event-kind]'))return;
  (event as CustomEvent<RequestInit>).detail.signal=AbortSignal.any([pending!.signal,AbortSignal.timeout(10000)]);
 });
 document.addEventListener('ajax:sent',event=>{
  if(!(event.target as HTMLElement).closest('[data-event-kind]'))return;
  const response=(event as CustomEvent<{headers:Headers;html:DocumentFragment|null}>).detail;
  if(!panel.open||response.headers.get('X-Event-Request')!==requestId)response.html=null;
 });
 document.addEventListener('ajax:merge',event=>{
  if((event.target as HTMLElement).id==='event-message-actions'){
   const content=(event as CustomEvent<{content:HTMLElement}>).detail.content;
   if(!detail.open||content.dataset.notification!==detail.dataset.notification)event.preventDefault();
   else document.querySelectorAll<HTMLElement>('[data-notification-id]').forEach(button=>{if(button.dataset.notificationId===detail.dataset.notification){button.dataset.unread='false';button.textContent=button.dataset.messageTitle!;}});
   return;
  }
  if((event.target as HTMLElement).id!=='event-content')return;
  const content=(event as CustomEvent<{content:HTMLElement}>).detail.content;
  if(!panel.open||content.dataset.request!==requestId)event.preventDefault();
 });
 document.addEventListener('click',event=>{
  const target=event.target as HTMLElement;
  const locations=target.closest('[data-event-kind="locations"]');
  const local=document.querySelector<HTMLDialogElement>('#locations-dialog');
  if(locations&&local){event.preventDefault();event.stopImmediatePropagation();local.showModal();return;}
 },true);
 document.querySelector('[data-event-close]')!.addEventListener('click',()=>panel.close());
 panel.addEventListener('close',()=>{clear();if(opener?.isConnected)opener.focus();});
 document.addEventListener('click',event=>{
  const button=(event.target as HTMLElement).closest<HTMLElement>('[data-message-title]');if(!button)return;
  detailOpener=button;document.getElementById('event-message-title')!.textContent=button.dataset.messageTitle!;
  detail.querySelector('[data-message-body]')!.textContent=button.dataset.messageBody!;
  detail.querySelector('[data-message-time]')!.textContent=button.dataset.messageTime!;
  const actions=document.getElementById('event-message-actions')!;actions.replaceChildren();delete detail.dataset.notification;
  const link=detail.querySelector<HTMLAnchorElement>('[data-message-link]')!;link.hidden=true;link.removeAttribute('href');
  detail.querySelector('[data-message-feedback]')!.textContent='';
  if(button.dataset.notificationId){
   detail.dataset.notification=button.dataset.notificationId;actions.dataset.notification=button.dataset.notificationId;
   link.href=button.dataset.messageHref!;link.hidden=false;
   if(button.dataset.unread==='true'){
    const form=document.createElement('form');form.method='post';form.action='/events/notifications/'+encodeURIComponent(button.dataset.notificationId)+'/read';form.setAttribute('x-target','event-message-actions');
    const csrf=document.createElement('input');csrf.type='hidden';csrf.name='_csrf';csrf.value=detail.dataset.csrf!;
    const submit=document.createElement('button');submit.className='btn btn-outline';submit.textContent='Mark as read';form.append(csrf,submit);actions.append(form);
   }else{actions.textContent='Already read.';}
  }
  detail.showModal();
 });
 detail.addEventListener('close',()=>{if(detailOpener?.isConnected)detailOpener.focus();});
 window.addEventListener('ajax:error',event=>{
  const target=event.target instanceof Element?event.target:null;
  const panelRequest=target?.closest('[data-event-kind]');
  const readRequest=target?.closest('#event-message-actions');
  if(!panelRequest&&!readRequest)return;
  if(panelRequest)status.textContent='Unable to load. Close and reopen to retry.';
  if(readRequest&&detail.open)detail.querySelector('[data-message-feedback]')!.textContent='Unable to update. Close and reopen this message to retry.';
 });
 interface Message {id:string;at:number;title:string;message:string;unread?:boolean;href?:string;}
 interface Snapshot {workload:Workload;workloadLinks:{exceptions:string|null;settlements:string|null};type:string;accessRevision:string;income:number|null;financeVisible:boolean;finance:{grossMinor:number;refundMinor:number;netMinor:number}|null;financeLinks:{payments:string;refunds:string};readinessLink:string|null;updatedAt:number;readiness:{available:number;busy:number;blocked:number;unknown:number;total:number};traffic:Message[];notifications:Message[];notificationUnread:number;notificationTotal:number;devices:{id:string;name:string;state:string;health:string;locationName:string}[];locations:{id:string}[];online:number;total:number;}
 const updateReadinessLink=(href:string|null|undefined)=>{
  const link=document.querySelector<HTMLAnchorElement>('[data-overview-readiness-link]');
  const fallback=document.querySelector<HTMLElement>('[data-overview-readiness-label]');
  const available=typeof href==='string' && href.startsWith('/dealer/details/readiness?');
  if(link){if(available)link.setAttribute('href',href);else link.removeAttribute('href');link.hidden=!available;}
  if(fallback)fallback.hidden=available;
 };
 interface Workload {exceptions?:{count:number|null};settlements?:{pendingMinor:number|null};}
 const updateWorkload=(workload:Workload={},links:{exceptions:string|null;settlements:string|null}={exceptions:null,settlements:null})=>{
  const nav=document.querySelector<HTMLElement>('[data-overview-workload]');
  if(nav)nav.hidden=!workload.exceptions&&!workload.settlements;
  for(const kind of ['exceptions','settlements'] as const){
   const link=document.querySelector<HTMLAnchorElement>(`[data-overview-workload-link="${kind}"]`),href=links[kind];
   if(link){const available=!!workload[kind]&&typeof href==='string'&&href.startsWith(`/dealer/details/${kind}?`);link.hidden=!available;if(available)link.setAttribute('href',href);else link.removeAttribute('href');}
  }
  const exceptions=document.querySelector('[data-overview-exceptions]');if(exceptions)exceptions.textContent=workload.exceptions?.count==null?'Unknown':String(workload.exceptions.count);
  const pending=document.querySelector('[data-overview-pending]');if(pending)pending.textContent=workload.settlements?.pendingMinor==null?'Unknown':new Intl.NumberFormat('en',{style:'currency',currency:'CNY'}).format(workload.settlements.pendingMinor/100);
 };
 let accessRevision:string|undefined;
 let socket:WebSocket|undefined,retry=0,timer:number|undefined,watchdog:number|undefined,stopped=false,lastMessage=0;
 const setCount=(kind:string,count:number)=>{const badge=document.querySelector<HTMLElement>(`[data-event-count="${kind}"]`);if(badge){badge.textContent=count>99?'99+':String(count);badge.title=String(count);badge.hidden=count===0;}
  if(kind!=='notifications')return;
  const launcher=document.querySelector<HTMLAnchorElement>('[data-event-launcher="notifications"]'),base=launcher?.dataset.eventLabel||'Operations notifications';
  if(launcher)launcher.setAttribute('aria-label',count?`${base}, ${count} unread`:base);
  const live=document.querySelector<HTMLElement>('[data-event-notification-status]');
  if(live&&live.dataset.count!==String(count)){live.dataset.count=String(count);live.textContent=count?`${count} unread operations notification${count===1?'':'s'}`:'No unread operations notifications';}
 };
 const connect=()=>{
  if(stopped)return;
  socket=new WebSocket(`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/events`);
  socket.onopen=()=>{retry=0;lastMessage=Date.now();status.textContent='Connected';};
  socket.onmessage=event=>{
   lastMessage=Date.now();let data:Snapshot;try{data=JSON.parse(event.data);}catch{return;}
   if(data.type!=='events')return;
   if(accessRevision!==undefined&&accessRevision!==data.accessRevision){detail.close();panel.close();document.querySelector<HTMLDialogElement>('#locations-dialog')?.close();}
   accessRevision=data.accessRevision;
   setCount('mqtt',data.traffic.length);setCount('notifications',data.notificationUnread);setCount('devices',data.devices.length);setCount('locations',data.locations.length);
   const money=(n:number|null)=>n===null?'—':new Intl.NumberFormat('en',{style:'currency',currency:'CNY'}).format(n/100);
   document.querySelectorAll<HTMLElement>('[data-overview-finance],[data-overview-finance-note]').forEach(el=>el.hidden=!data.financeVisible);
   document.querySelectorAll<HTMLElement>('[data-overview-money]').forEach(el=>el.textContent=money(data.finance?.[el.dataset.overviewMoney as 'grossMinor'|'refundMinor'|'netMinor']??null));
   document.querySelectorAll<HTMLAnchorElement>('[data-overview-finance-link]').forEach(el=>el.href=data.financeLinks[el.dataset.overviewFinanceLink as 'payments'|'refunds']);
   const income=document.querySelector<HTMLElement>('[data-overview-revenue]');if(income)income.textContent=money(data.income);
   const updated=document.querySelector('[data-overview-updated]');if(updated)updated.textContent=new Date(data.updatedAt).toISOString();
   updateReadinessLink(data.readinessLink);
   updateWorkload(data.workload,data.workloadLinks);
   const ready=document.querySelector('[data-overview-ready]');if(ready)ready.textContent=`${data.readiness.available}/${data.readiness.total}`;
   const readiness=document.querySelector('[data-overview-readiness]');if(readiness)readiness.textContent=`${data.readiness.busy} busy · ${data.readiness.blocked} blocked · ${data.readiness.unknown} unknown`;
   const locations=document.querySelector('[data-overview-locations]');if(locations)locations.textContent=String(data.locations.length);
   const online=document.querySelector('[data-overview-online]');if(online)online.textContent=`${data.online}/${data.total}`;
   document.dispatchEvent(new CustomEvent('fleet-events',{detail:data}));
   const kind=panel.dataset.kind;
   if(panel.open&&kind==='notifications'){
    const nav=document.querySelector<HTMLElement>('[data-notification-pages]'),pages=Math.max(1,Math.ceil(data.notificationTotal/100)),page=Number(panel.dataset.page??1);
    if(nav&&nav.dataset.pages!==String(pages)&&!nav.contains(document.activeElement)){
     const children:HTMLElement[]=[];
     for(const n of [page-1,page+1].filter(n=>n>0&&n<=pages)){
      const link=document.createElement('a');link.className='btn btn-ghost';link.href='/events/panel/notifications?page='+n;link.dataset.eventKind='notifications';link.dataset.eventLabel='Operations notifications';link.setAttribute('x-on:click.prevent',"$dispatch('notification-page',{link:$el})");link.textContent=n<page?'Newer notifications':'Older notifications';children.push(link);
     }
     const label=document.createElement('span');label.textContent=`Page ${page} of ${pages}`;children.push(label);nav.replaceChildren(...children);nav.dataset.pages=String(pages);
    }
   }
   if(panel.open&&!detail.open&&(kind==='mqtt'||kind==='notifications')&&panel.dataset.page==='1'){
    const list=document.querySelector<HTMLElement>(`[data-event-list="${kind}"]`);
    if(list && !list.contains(document.activeElement)){
     const fragment=document.createDocumentFragment();
     for(const entry of kind==='mqtt'?data.traffic:data.notifications){
      const row=document.createElement('article');row.className='event-item';
      const button=document.createElement('button');button.type='button';button.className='event-message-link';button.textContent=entry.title+(entry.unread?' · Unread':'');
      button.dataset.messageTitle=entry.title;button.dataset.messageBody=entry.message;button.dataset.messageTime=new Date(entry.at).toISOString();
      if(kind==='notifications'){button.dataset.notificationId=entry.id;button.dataset.unread=String(entry.unread);button.dataset.messageHref=entry.href!;}
      const time=document.createElement('time');time.textContent=button.dataset.messageTime;row.append(button,time);fragment.append(row);
     }
     if(!fragment.childNodes.length){const empty=document.createElement('p');empty.textContent='No records yet.';fragment.append(empty);}
     list.replaceChildren(fragment);
    }
   }
  };
  socket.onclose=event=>{
   if(stopped)return;
   if(event.code===1008){stopped=true;clear();panel.close();document.querySelector<HTMLDialogElement>('#locations-dialog')?.close();document.querySelector('[data-location-cards]')?.replaceChildren();
    document.dispatchEvent(new CustomEvent('fleet-access-ended'));
    updateReadinessLink(null);
    updateWorkload();
    document.querySelectorAll<HTMLElement>('[data-overview-finance],[data-overview-finance-note]').forEach(el=>el.hidden=true);
    document.querySelectorAll<HTMLElement>('[data-overview-money],[data-overview-revenue],[data-overview-ready],[data-overview-online],[data-overview-readiness],[data-overview-locations]').forEach(el=>el.textContent='—');
    status.textContent='Session ended. Reload to sign in.';return;}
   status.textContent='Disconnected · Reconnecting…';timer=window.setTimeout(connect,Math.min(30000,1000*2**Math.min(retry++,5))+Math.random()*500);
  };
  socket.onerror=()=>socket?.close();
 };
 const start=()=>{stopped=false;connect();watchdog=window.setInterval(()=>{if(socket?.readyState===WebSocket.OPEN&&Date.now()-lastMessage>45000)socket.close();},15000);};
 window.addEventListener('pagehide',()=>{stopped=true;clearTimeout(timer);clearInterval(watchdog);socket?.close();});
 window.addEventListener('pageshow',event=>{if(event.persisted)start();});start();
})();
