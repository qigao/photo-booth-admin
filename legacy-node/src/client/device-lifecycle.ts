(() => {
 for (const dialog of Array.from(document.querySelectorAll<HTMLDialogElement>('dialog[id^="lifecycle-"]'))) {
  dialog.addEventListener('keydown', event => {
   if (event.key !== 'Tab' || !dialog.open) return;
   const controls = Array.from(dialog.querySelectorAll<HTMLElement>('button,input:not([type="hidden"]),textarea,select,a[href]'))
    .filter(control => control.tabIndex >= 0 && !control.matches(':disabled') && control.getClientRects().length > 0);
   const first = controls[0], last = controls.at(-1);
   if (event.shiftKey && event.target === first) { event.preventDefault(); last?.focus(); }
   else if (!event.shiftKey && event.target === last) { event.preventDefault(); first?.focus(); }
  });
 }
})();
