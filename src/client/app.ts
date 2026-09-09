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
