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
   opener=link;clear();panel.dataset.kind=link.dataset.eventKind!;
   document.getElementById('event-title')!.textContent=link.getAttribute('aria-label')!;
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
  detail.querySelector('[data-message-time]')!.textContent=button.dataset.messageTime!;detail.showModal();
 });
 detail.addEventListener('close',()=>{if(detailOpener?.isConnected)detailOpener.focus();});
 window.addEventListener('ajax:error',()=>{status.textContent='Unable to load. Close and reopen to retry.';});
 interface Message {id:string;at:number;title:string;message:string;unread?:boolean;}
 interface Snapshot {type:string;accessRevision:string;income:number|null;traffic:Message[];notifications:Message[];devices:{id:string;name:string;state:string;health:string;locationName:string}[];locations:{id:string}[];online:number;total:number;}
 let accessRevision:string|undefined;
 let socket:WebSocket|undefined,retry=0,timer:number|undefined,watchdog:number|undefined,stopped=false,lastMessage=0;
 const setCount=(kind:string,count:number)=>{const badge=document.querySelector<HTMLElement>(`[data-event-count="${kind}"]`);if(badge){badge.textContent=count>99?'99+':String(count);badge.hidden=count===0;}};
 const connect=()=>{
  if(stopped)return;
  socket=new WebSocket(`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/events`);
  socket.onopen=()=>{retry=0;lastMessage=Date.now();status.textContent='Connected';};
  socket.onmessage=event=>{
   lastMessage=Date.now();let data:Snapshot;try{data=JSON.parse(event.data);}catch{return;}
   if(data.type!=='events')return;
   if(accessRevision!==undefined&&accessRevision!==data.accessRevision){detail.close();panel.close();document.querySelector<HTMLDialogElement>('#locations-dialog')?.close();}
   accessRevision=data.accessRevision;
   setCount('mqtt',data.traffic.length);setCount('notifications',data.notifications.filter(n=>n.unread).length);setCount('devices',data.devices.length);setCount('locations',data.locations.length);
   const income=document.querySelector<HTMLElement>('[data-overview-revenue]');if(income){income.textContent=data.income===null?'—':new Intl.NumberFormat('en',{style:'currency',currency:'CNY'}).format(data.income/100);income.closest<HTMLElement>('article')!.hidden=data.income===null;}
   const online=document.querySelector('[data-overview-online]');if(online)online.textContent=`${data.online}/${data.total}`;
   document.dispatchEvent(new CustomEvent('fleet-events',{detail:data}));
   const kind=panel.dataset.kind;
   if(panel.open&&!detail.open&&(kind==='mqtt'||kind==='notifications')){
    const list=document.querySelector<HTMLElement>(`[data-event-list="${kind}"]`);
    if(list && !list.contains(document.activeElement)){
     const fragment=document.createDocumentFragment();
     for(const entry of kind==='mqtt'?data.traffic:data.notifications){
      const row=document.createElement('article');row.className='event-item';
      const button=document.createElement('button');button.type='button';button.className='event-message-link';button.textContent=entry.title;
      button.dataset.messageTitle=entry.title;button.dataset.messageBody=entry.message;button.dataset.messageTime=new Date(entry.at).toISOString();
      const time=document.createElement('time');time.textContent=button.dataset.messageTime;row.append(button,time);fragment.append(row);
     }
     if(!fragment.childNodes.length){const empty=document.createElement('p');empty.textContent='No records yet.';fragment.append(empty);}
     list.replaceChildren(fragment);
    }
   }
  };
  socket.onclose=event=>{
   if(stopped)return;
   if(event.code===1008){stopped=true;clear();panel.close();document.querySelector<HTMLDialogElement>('#locations-dialog')?.close();document.querySelector('[data-location-cards]')?.replaceChildren();status.textContent='Session ended. Reload to sign in.';return;}
   status.textContent='Disconnected · Reconnecting…';timer=window.setTimeout(connect,Math.min(30000,1000*2**Math.min(retry++,5))+Math.random()*500);
  };
  socket.onerror=()=>socket?.close();
 };
 const start=()=>{stopped=false;connect();watchdog=window.setInterval(()=>{if(socket?.readyState===WebSocket.OPEN&&Date.now()-lastMessage>45000)socket.close();},15000);};
 window.addEventListener('pagehide',()=>{stopped=true;clearTimeout(timer);clearInterval(watchdog);socket?.close();});
 window.addEventListener('pageshow',event=>{if(event.persisted)start();});start();
})();
