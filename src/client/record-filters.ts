(() => {
 const dialog=document.querySelector<HTMLDialogElement>('[data-record-filter-dialog]');
 const opener=document.querySelector<HTMLButtonElement>('[data-record-filter-open]');
 const form=dialog?.querySelector<HTMLFormElement>('[data-record-filters]');
 if(!dialog||!opener||!form)return;
 const from=form.querySelector<HTMLInputElement>('[name="from"]')!,to=form.querySelector<HTMLInputElement>('[name="to"]')!,timezone=form.querySelector<HTMLSelectElement>('[name="timezone"]')!;
 const validate=()=>{
  to.setCustomValidity('');
  const today=new Date(Date.now()+(timezone.value==='Asia/Shanghai'?28800000:0)).toISOString().slice(0,10);
  from.max=to.max=today;
  const days=(to.valueAsNumber-from.valueAsNumber)/86400000+1;
  if(Number.isFinite(days)&&(days<1||days>366))to.setCustomValidity('Choose an end date on or after the start date, within 366 calendar days.');
 };
 form.addEventListener('input',validate);form.addEventListener('change',validate);
 opener.addEventListener('click',()=>{validate();dialog.showModal();});
 dialog.addEventListener('close',()=>opener.focus());
 dialog.addEventListener('keydown',event=>{
  if(event.key!=='Tab')return;
  const controls=Array.from(dialog.querySelectorAll<HTMLElement>('button,input:not([type="hidden"]),select'));
  if(event.shiftKey&&event.target===controls[0]){event.preventDefault();controls.at(-1)?.focus();}
  else if(!event.shiftKey&&event.target===controls.at(-1)){event.preventDefault();controls[0]?.focus();}
 });
 validate();
})();
