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
  Alpine.data('dashboard', () => ({
    mobileOpen: false,
    openBooking() {
      this.mobileOpen = false;
      document.getElementById('form-message')?.replaceChildren();
      const dialog = this.$refs.bookingDialog;
      if (dialog instanceof HTMLDialogElement) dialog.showModal();
    },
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

const liveStatus = document.querySelector<HTMLElement>('[data-live-device]');
if (liveStatus) {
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
    socket.onopen = () => { retryMs = 1000; liveStatus.textContent = 'Live updates connected'; };
    socket.onmessage = event => {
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
  window.addEventListener('pagehide', () => {
    stopped = true; clearTimeout(retryTimer); clearTimeout(refreshTimer); socket?.close();
  });
  window.addEventListener('pageshow', event => { if (event.persisted) { stopped = false; connect(); } });
  connect();
}
