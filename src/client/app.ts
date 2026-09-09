declare const Alpine: typeof import('alpinejs');

interface BeforeSwapDetail {
  xhr: XMLHttpRequest;
  shouldSwap: boolean;
  isError: boolean;
}

interface DocumentEventMap {
  'htmx:beforeSwap': CustomEvent<BeforeSwapDetail>;
}

document.addEventListener('alpine:init', () => {
  Alpine.data('collectionViewer', (indices:number[]) => ({
    indices, selected:indices[0] ?? -1, zoomed:false,
    select(index:number) {
      if(!this.indices.includes(index))return;
      const restore=!!document.activeElement?.closest('[data-viewer-panel],.viewer-thumbnail');
      this.selected=index;this.zoomed=false;
      if(restore)this.$nextTick(()=>this.$el.querySelector<HTMLButtonElement>(`[data-viewer-thumb="${index}"]`)?.focus({preventScroll:true}));
    },
    move(step:number) { const position=this.indices.indexOf(this.selected)+step;if(position>=0&&position<this.indices.length)this.select(this.indices[position]); },
    key(event:KeyboardEvent) {
      const target=event.target as HTMLElement;
      if(target.closest('input,textarea,select,form,summary') || (this.zoomed && target.closest('.viewer-stage')))return;
      if(event.key==='ArrowRight'||event.key==='ArrowLeft'){event.preventDefault();this.move(event.key==='ArrowRight'?1:-1);}
    },
  }));
  Alpine.data('dashboard', () => ({
    mobileOpen: false,

  }));
});

document.addEventListener('htmx:beforeSwap', event => {
  if ([409, 422].includes(event.detail.xhr.status)) {
    event.detail.shouldSwap = true;
    event.detail.isError = false;
  }
});

function showRequestError(visible: boolean): void {
  const message = document.getElementById('request-error');
  if (message) message.hidden = !visible;
}

for (const name of ['htmx:responseError', 'htmx:sendError']) {
  document.addEventListener(name, () => showRequestError(true));
}
document.addEventListener('htmx:beforeRequest', () => showRequestError(false));

function startDeviceLive(root: ParentNode): () => void {
  const liveStatus = root.querySelector<HTMLElement>('[data-live-device]');
  if (!liveStatus) return () => {};
  let retryMs = 1000;
  let retryTimer: number | undefined;
  let refreshTimer: number | undefined;
  let socket: WebSocket | undefined;
  let stopped = false;
  const connect = () => {
    if (stopped) return;
    const url = new URL('/live', location.href);
    url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    url.searchParams.set('device', liveStatus.dataset.liveDevice!);
    socket = new WebSocket(url);
    socket.onopen = () => { if (stopped) return; retryMs = 1000; liveStatus.textContent = 'Live updates connected'; };
    socket.onmessage = event => {
      if (stopped) return;
      try {
        if (JSON.parse(String(event.data)).type !== 'snapshot') return;
        // Refresh only the status/history fragment; leave editable forms and focus intact.
        if (refreshTimer !== undefined) return;
        refreshTimer = window.setTimeout(() => {
          refreshTimer = undefined;
          document.body.dispatchEvent(new CustomEvent('device-update', { bubbles: true }));
        }, 100);
      } catch { /* Ignore unsupported messages. */ }
    };
    socket.onclose = event => {
      if (stopped) return;
      if (event.code === 1008) {
        liveStatus.textContent = 'Live access ended. The device may have been removed or your session expired. Reload to continue.';
        return;
      }
      liveStatus.textContent = 'Live updates disconnected. Reconnecting… Displayed status may be out of date.';
      retryTimer = window.setTimeout(connect, retryMs);
      retryMs = Math.min(retryMs * 2, 30_000);
    };
  };
  connect();
  return () => { stopped = true; clearTimeout(retryTimer); clearTimeout(refreshTimer); socket?.close(); };
}

// The detail page stays readable; each action opens its own focused modal.
let stopPageLive = startDeviceLive(document);
window.addEventListener('pagehide', () => stopPageLive());
window.addEventListener('pageshow', event => { if (event.persisted) { stopPageLive(); stopPageLive = startDeviceLive(document); } });
const deviceModal = document.querySelector<HTMLDialogElement>('[data-device-modal]');
if (deviceModal) {
  const dialog = deviceModal;
  const content = dialog.querySelector<HTMLElement>('[data-device-body]')!;
  const error = dialog.querySelector<HTMLElement>('[data-device-error]')!;
  const closeButton = dialog.querySelector<HTMLButtonElement>('[data-device-close]')!;
  const htmx = (window as unknown as { htmx: { process(element: HTMLElement): void; remove(element: Element): void; trigger(element: Element, name: string): void } }).htmx;
  let busy = false, dirty = false, changed = false;
  let returnFocus: HTMLElement | null = null;
  let stopLive = () => {};
  const setBusy = (value: boolean) => {
    busy = value; content.inert = value; closeButton.disabled = value;
    dialog.setAttribute('aria-busy', String(value));
  };
  const canLeave = () => !busy && (!dirty || window.confirm('Discard unsaved device changes?')) &&
    (!content.querySelector('[data-device-secret]') || window.confirm('Have you saved this credential? It will not be shown again.'));
  const showError = (message: string) => { error.textContent = message; error.hidden = false; };
  const clearContent = () => {
    stopLive();
    content.querySelectorAll('[hx-get]').forEach(element => htmx.trigger(element, 'htmx:abort'));
    // Let HTMX release body listeners before removing a status fragment.
    Array.from(content.children).forEach(element => htmx.remove(element));
  };
  const mount = () => {
    stopLive();
    htmx.process(content);
    document.getElementById('device-modal-title')!.textContent = content.querySelector('[data-action-title]')?.textContent ?? 'Device action';
    closeButton.focus();
  };
  const readFragment = async (response: Response) => {
    if (response.redirected || !response.ok || !response.headers.get('content-type')?.includes('text/html')) {
      throw new Error('Unable to load device management. Check your session and access, then try again.');
    }
    const html = await response.text();
    if (!html.includes('data-device-content')) throw new Error('Device management is unavailable. Reload to sign in again.');
    return html;
  };
  const load = async (path: string) => readFragment(await fetch(`${path}?fragment=1`, { signal: AbortSignal.timeout(10_000) }));
  const open = async (path: string, trigger: HTMLElement) => {
    if (!canLeave()) return;
    if (!dialog.open) { returnFocus = trigger; dialog.showModal(); }
    error.hidden = true; setBusy(true);
    try { const html = await load(path); clearContent(); content.innerHTML = html; dirty = false; mount(); }
    catch (cause) { showError(cause instanceof Error ? cause.message : 'Unable to load device.'); }
    finally { setBusy(false); closeButton.focus(); }
  };
  document.addEventListener('click', event => {
    if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a[href]') : null;
    if (!link || link.target === '_blank') return;
    if (link.hasAttribute('data-device-return')) { if (!canLeave()) event.preventDefault(); return; }
    const url = new URL(link.href);
    if (url.origin !== location.origin || !/^\/devices\/[^/]+\/actions\/(edit|diagnostic|connection|simulation|delete)$/.test(url.pathname)) return;
    event.preventDefault(); void open(url.pathname, link);
  });
  const close = () => { if (canLeave()) dialog.close(); };
  closeButton.addEventListener('click', close);
  dialog.addEventListener('cancel', event => { event.preventDefault(); close(); });
  content.addEventListener('input', () => { dirty = true; });
  content.addEventListener('change', () => { dirty = true; });
  content.addEventListener('submit', async event => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement) || !form.hasAttribute('data-device-action')) return;
    event.preventDefault();
    if (busy || (form.dataset.confirm && !window.confirm(form.dataset.confirm))) return;
    const body = new URLSearchParams();
    new FormData(form).forEach((value, key) => { if (typeof value === 'string') body.append(key, value); });
    error.hidden = true; setBusy(true);
    try {
      const response = await fetch(form.action, { method: 'POST', headers: { Accept: 'application/json', 'X-Device-Modal': '1' }, body, signal: AbortSignal.timeout(10_000) });
      if (response.redirected) throw new Error('Your session expired. Reload to sign in again.');
      if (!response.ok) {
        const result = response.headers.get('content-type')?.includes('application/json') ? await response.json() as { error?: string } : null;
        throw new Error(result?.error ?? 'Unable to save. Check your access and try again.');
      }
      changed = true; dirty = false;
      if (!response.headers.get('content-type')?.includes('text/html')) {
        const result = await response.json() as { redirect: string };
        setBusy(false); dialog.close(); location.assign(result.redirect); return;
      }
      // Credential secrets remain only in this response and are cleared on close.
      const html = await readFragment(response);
      clearContent(); content.innerHTML = html; mount();
    } catch (cause) { showError(cause instanceof Error ? cause.message : 'Request failed. Check the device before retrying.'); }
    finally { setBusy(false); closeButton.focus(); }
  });
  dialog.addEventListener('close', () => {
    clearContent(); content.replaceChildren(); dirty = false; error.hidden = true;
    if (changed) {
      document.dispatchEvent(new CustomEvent('device-management-changed'));
      const filters = document.querySelector('.device-filters');
      if (filters) htmx.trigger(filters, 'submit');
      changed = false;
    }
    const parentDialog = returnFocus?.closest('dialog');
    if (returnFocus?.isConnected && (!parentDialog || parentDialog.open)) returnFocus.focus();
    else { const main = document.querySelector<HTMLElement>('#main'); main?.setAttribute('tabindex', '-1'); main?.focus(); }
  });
  window.addEventListener('pagehide', () => { stopLive(); content.querySelector('[data-device-secret]')?.remove(); });
  window.addEventListener('pageshow', event => { if (event.persisted && dialog.open) { stopLive(); stopLive = startDeviceLive(content); } });
  if (content.querySelector('[data-device-content]')) { dialog.showModal(); mount(); }
}

let statusView: { open: boolean; focusHref?: string; focusSummary: boolean } | undefined;
document.addEventListener('htmx:beforeSwap', event => {
  const target = (event.detail as BeforeSwapDetail & { target?: HTMLElement }).target;
  if (target?.id !== 'device-live-status') return;
  const history = target.querySelector<HTMLDetailsElement>('[data-check-history]');
  const focused = document.activeElement;
  statusView = { open: history?.open ?? false, focusSummary: focused === history?.querySelector('summary'),
    focusHref: focused instanceof HTMLAnchorElement && target.contains(focused) ? focused.href : undefined };
});

const mqttPanel = document.querySelector<HTMLElement>('[data-mqtt-panel]');
if (mqttPanel) {
  const feed = mqttPanel.querySelector<HTMLElement>('[data-mqtt-feed]')!;
  const status = mqttPanel.querySelector<HTMLElement>('[data-mqtt-status]')!;
  const pause = mqttPanel.querySelector<HTMLButtonElement>('[data-mqtt-pause]')!;
  let paused = false, stopped = false, loading = false, last = '';
  let request: AbortController | undefined;
  interface Traffic { sequence: number; at: number; deviceName: string; direction: 'RX' | 'TX'; type: string; summary: string; }
  const refresh = async () => {
    if (paused || stopped || loading || document.hidden) return;
    loading = true; request = new AbortController();
    try {
      const response = await fetch('/mqtt/activity', { signal: AbortSignal.any([request.signal, AbortSignal.timeout(8000)]) });
      if (!response.ok || response.redirected || !response.headers.get('content-type')?.includes('application/json')) throw new Error('Activity unavailable. Reload to check your session.');
      const data = await response.json() as { entries: Traffic[] };
      if (paused || stopped) return;
      if (!Array.isArray(data.entries)) throw new Error('Activity response unavailable.');
      const signature = JSON.stringify(data.entries.map(entry => entry.sequence));
      if (signature !== last) {
        const fragment = document.createDocumentFragment();
        for (const entry of data.entries) {
          const row = document.createElement('article'); row.className = 'mqtt-entry';
          const header = document.createElement('div'); header.className = 'mqtt-entry-heading';
          const kind = document.createElement('span'); kind.className = `mqtt-direction ${entry.direction === 'RX' ? 'mqtt-rx' : 'mqtt-tx'}`;
          kind.textContent = `${entry.direction} · ${entry.type}`;
          const time = document.createElement('time'); time.dateTime = new Date(entry.at).toISOString();
          time.textContent = `${time.dateTime.slice(11, 19)} UTC`; time.title = time.dateTime;
          header.append(kind, time);
          const name = document.createElement('strong'); name.textContent = entry.deviceName;
          const summary = document.createElement('p'); summary.textContent = entry.summary;
          row.append(header, name, summary); fragment.append(row);
        }
        if (!data.entries.length) { const empty = document.createElement('p'); empty.className = 'mqtt-empty'; empty.textContent = 'No MQTT messages yet. Records appear when devices report status or receive checks.'; fragment.append(empty); }
        const scroll = feed.scrollTop;
        feed.replaceChildren(fragment); feed.scrollTop = scroll; last = signature;
      }
      status.textContent = 'Live · Refreshes every 3 seconds';
    } catch (error) { if (!paused && !stopped) status.textContent = error instanceof Error ? error.message : 'Activity unavailable. Retrying…'; }
    finally { loading = false; }
  };
  pause.addEventListener('click', () => {
    paused = !paused; pause.textContent = paused ? 'Resume' : 'Pause'; pause.setAttribute('aria-pressed', String(paused));
    status.textContent = paused ? 'Paused · Displayed messages are frozen' : 'Resuming…';
    if (!paused) void refresh();
  });
  const timer = window.setInterval(() => void refresh(), 3000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) void refresh(); });
  window.addEventListener('pagehide', () => { stopped = true; request?.abort(); });
  window.addEventListener('pageshow', event => { if (event.persisted) { stopped = false; void refresh(); } });
  // A bfcache return resumes the existing interval; page destruction clears it automatically.
  void timer; void refresh();
}
document.addEventListener('htmx:afterSwap', event => {
  const target = (event as CustomEvent<{ target?: HTMLElement }>).detail.target;
  if (target?.id !== 'device-live-status' || !statusView) return;
  const history = target.querySelector<HTMLDetailsElement>('[data-check-history]');
  if (history) history.open = statusView.open;
  if (!document.querySelector('dialog[open]')) {
    if (statusView.focusSummary) history?.querySelector('summary')?.focus({ preventScroll: true });
    if (statusView.focusHref) Array.from(target.querySelectorAll('a')).find(link => link.href === statusView!.focusHref)?.focus({ preventScroll: true });
  }
  statusView = undefined;
});
