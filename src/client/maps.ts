interface MappedLocation {
  id: string; name: string; address: string; latitude: number | null; longitude: number | null;
  operatingStatus: 'active' | 'maintenance' | 'inactive'; total: number; online: number; offline: number; attention: number; unknown: number;
}

interface MappedDevice { id: string; name: string; serial: string; model: string; locationId: string; connectionState: string; health: string; firmwareVersion: string | null; }

const mapElement = document.querySelector<HTMLElement>('[data-location-map]');
if (mapElement && typeof L !== 'undefined') {
  const map = L.map(mapElement, { scrollWheelZoom: false }).setView([20, 0], 2);
  const message = document.querySelector<HTMLElement>('[data-map-message]')!;
  const tiles = L.tileLayer(mapElement.dataset.tileUrl!, { maxZoom: 19, attribution: mapElement.dataset.attribution! }).addTo(map);
  tiles.on('tileerror', () => { message.textContent = 'Map tiles are unavailable. The location list and coordinate fields still work.'; });
  const markers = L.layerGroup().addTo(map);
  const editor = document.querySelector<HTMLFormElement>('[data-location-editor]');
  const manager = document.querySelector<HTMLDialogElement>('[data-map-manager]');
  const deviceEditor = document.querySelector<HTMLFormElement>('[data-device-editor]');
  const deviceList = document.querySelector<HTMLElement>('[data-map-device-list]');
  const errorBox = document.querySelector<HTMLElement>('[data-map-error]');
  let devices: MappedDevice[] = [];
  let dirty = false, busy = false, popupOpen = false, generation = 0;
  let returnFocus: HTMLElement | null = null;
  const popupFocus = new WeakMap<HTMLElement, () => HTMLElement | null>();
  let popupReturnFocus: () => HTMLElement | null = () => mapElement;
  const field = (form: HTMLFormElement, name: string) => form.elements.namedItem(name) as HTMLInputElement | HTMLSelectElement;
  const button = (label: string, run: () => void) => { const node = document.createElement('button'); node.type = 'button'; node.className = 'btn btn-ghost btn-sm'; node.textContent = label; node.onclick = run; return node; };
  const input = (name: string) => editor?.elements.namedItem(name) as HTMLInputElement | null;
  let pin: import('leaflet').Marker | undefined;
  let picker: import('leaflet').Map | undefined, pickerPin: import('leaflet').Marker | undefined;
  let fitted = false;
  let locations: MappedLocation[] = [];
  let disposed = false;
  const text = (tag: string, value: string) => { const node = document.createElement(tag); node.textContent = value; return node; };
  const state = (site: MappedLocation) => site.operatingStatus !== 'active' ? 'paused' : site.offline || site.attention ? 'attention' : site.total && site.online === site.total && !site.unknown ? 'online' : 'unknown';
  const statusText = (site: MappedLocation) => `${site.online}/${site.total} online · ${site.offline} offline/stale · ${site.attention} alerts`;
  const siteStatus = (site: MappedLocation) => { const node = text('p', statusText(site)); node.dataset.siteStatus = site.id; return node; };
  const deviceStatus = (device: MappedDevice) => `${device.connectionState} · ${device.health}`;
  const render = () => {
    markers.clearLayers();
    const cards = document.querySelector<HTMLElement>('[data-location-cards]')!;
    const active = cards.contains(document.activeElement) ? document.activeElement as HTMLElement : null;
    const focusedHref = active instanceof HTMLAnchorElement ? active.href : null;
    const focusedLocation = active instanceof HTMLButtonElement ? active.closest<HTMLElement>('[data-location-id]')?.dataset.locationId : null;
    cards.replaceChildren();
    const bounds: import('leaflet').LatLngTuple[] = [];
    for (const site of locations) {
      const content = document.createElement('article'); content.className = `location-card status-${state(site)}`; content.dataset.locationId = site.id;
      const link = document.createElement('a'); link.href = `/locations/${site.id}`; link.textContent = site.name; link.className = 'device-link';
      if (manager) link.onclick = event => { event.preventDefault(); editLocation(site); };
      content.append(manager ? link : text('strong', site.name), text('small', site.address || 'Address not specified'), text('strong', site.operatingStatus), siteStatus(site));
      const devices = document.createElement('a'); devices.href = `/devices?locationId=${site.id}`; devices.textContent = 'View devices →'; if (manager) devices.onclick = event => { event.preventDefault(); manageDevices(site); }; if (manager) content.append(devices);
      if (site.latitude !== null && site.longitude !== null) {
        const point: import('leaflet').LatLngTuple = [site.latitude, site.longitude]; bounds.push(point);
        const symbol = state(site) === 'attention' ? '▲' : state(site) === 'paused' ? '■' : state(site) === 'online' ? '●' : '○';
        const marker = L.marker(point, { title: `${site.name}: ${statusText(site)}`, alt: site.name, icon: L.divIcon({ className: `location-pin status-${state(site)}`, html: symbol, iconSize: [30, 30], iconAnchor: [15, 15] }) });
        const popup = siteActions(site);
        popupFocus.set(popup, () => marker.getElement() ?? mapElement);
        marker.bindPopup(popup).addTo(markers);
        const focus = document.createElement('button'); focus.type = 'button'; focus.className = 'btn btn-ghost btn-sm'; focus.textContent = 'Show on map'; focus.onclick = () => { document.querySelector<HTMLDialogElement>('#locations-dialog')?.close(); map.setView(point, 15); marker.openPopup(); mapElement.scrollIntoView({ block: 'nearest' }); }; content.append(focus);
      } else content.append(text('small', 'Not positioned'), button(manager ? 'Location actions' : 'View status', () => {
        document.querySelector<HTMLDialogElement>('#locations-dialog')?.close();
        const popup = siteActions(site);
        popupFocus.set(popup, () => document.querySelector<HTMLElement>('[data-event-kind="locations"]') ?? mapElement);
        L.popup().setLatLng(map.getCenter()).setContent(popup).openOn(map); mapElement.scrollIntoView({ block: 'nearest' });
      }));
      cards.append(content);
    }
    if (!locations.length) cards.append(text('p', 'No locations yet. Add a venue to begin.'));
    if (focusedHref) Array.from(cards.querySelectorAll('a')).find(link => link.href === focusedHref)?.focus({ preventScroll: true });
    if (focusedLocation) Array.from(cards.querySelectorAll<HTMLElement>('[data-location-id]')).find(card => card.dataset.locationId === focusedLocation)?.querySelector('button')?.focus({ preventScroll: true });
    if (!fitted && bounds.length) { map.fitBounds(bounds, { maxZoom: 14, padding: [30, 30] }); fitted = true; }
    const sum = (key: 'total' | 'online' | 'offline' | 'attention') => locations.reduce((total, site) => total + site[key], 0);
    document.querySelector('[data-fleet-summary]')!.textContent = `${locations.length} locations · ${sum('total')} devices · ${sum('online')} online · ${sum('offline')} offline/stale · ${sum('attention')} hardware alerts`;
  };
  const setupPicker = () => {
    if (!picker) {
      const element = document.querySelector<HTMLElement>('[data-location-picker]')!;
      picker = L.map(element, { scrollWheelZoom: false }).setView(map.getCenter(), map.getZoom());
      L.tileLayer(mapElement.dataset.tileUrl!, { maxZoom: 19, attribution: mapElement.dataset.attribution! }).addTo(picker).on('tileerror', () => { if (manager?.open) errorBox!.textContent = 'Map tiles unavailable. Use address search or enter coordinates.'; });
      picker.on('click', event => { if (!busy) { place(event.latlng.lat, event.latlng.lng, false); dirty = true; } });
    }
    requestAnimationFrame(() => { if (!disposed && manager?.open && !editor!.hidden) picker?.invalidateSize({ pan: false }); });
  };
  const place = (lat: number, lng: number, zoom = true) => {
    if (!editor || busy) return;
    lng = L.latLng(lat, lng).wrap().lng;
    input('latitude')!.value = lat.toFixed(6); input('longitude')!.value = lng.toFixed(6);
    if (!pin) {
      pin = L.marker([lat, lng], { draggable: true, title: 'Selected location: drag to adjust', alt: 'Selected location' }).addTo(map);
      pin.on('dragend', () => { const position = pin!.getLatLng(); place(position.lat, position.lng, false); dirty = true; });
    } else pin.setLatLng([lat, lng]);
    setupPicker();
    if (!pickerPin) {
      pickerPin = L.marker([lat, lng], { draggable: true, title: 'Drag to adjust address position', alt: 'Selected address' }).addTo(picker!);
      pickerPin.on('dragend', () => { const position = pickerPin!.getLatLng(); place(position.lat, position.lng, false); dirty = true; });
    } else pickerPin.setLatLng([lat, lng]);
    if (zoom) { map.setView([lat, lng], 15); picker!.setView([lat, lng], 15); }

    fitted = true; message.textContent = 'Pin selected. Review the address, then save the location.';
    document.querySelector('[data-location-feedback]')!.textContent = 'Position selected. Review the address before saving.';
  };
  const setBusy = (value: boolean) => {
    busy = value;
    if (manager) { manager.inert = value; manager.setAttribute('aria-busy', String(value)); }
    if (value) { pin?.dragging?.disable(); pickerPin?.dragging?.disable(); } else { pin?.dragging?.enable(); pickerPin?.dragging?.enable(); }
  };
  const canSwitch = () => !busy && (!dirty || window.confirm('Discard unsaved changes?'));
  const clearPin = () => { if (pin) map.removeLayer(pin); pin = undefined; if (pickerPin) picker?.removeLayer(pickerPin); pickerPin = undefined; };
  const show = (title: string, mode: 'location' | 'device' | 'list') => {
    if (!manager || !canSwitch()) return false;
    generation++; dirty = false; errorBox!.textContent = '';
    if (!manager.open) returnFocus = document.activeElement?.closest('.leaflet-popup') ? popupReturnFocus() : document.activeElement as HTMLElement;
    map.closePopup(); clearPin();
    editor!.hidden = mode !== 'location'; deviceEditor!.hidden = mode !== 'device'; deviceList!.hidden = mode !== 'list';
    document.getElementById('map-manager-title')!.textContent = title;
    if (!manager.open) manager.showModal();
    return true;
  };
  const close = () => {
    if (!manager || !canSwitch()) return;
    generation++; manager.close(); clearPin(); map.closePopup();
    if (returnFocus?.isConnected) returnFocus.focus({ preventScroll: true }); else mapElement.focus({ preventScroll: true });
    // Closing and restoring focus can emit the input's final change event.
    dirty = false;
    void refresh();
  };
  const editLocation = (site: MappedLocation | null, point?: import('leaflet').LatLng) => {
    if (!show(site ? `Edit ${site.name}` : 'Add location', 'location')) return;
    editor!.reset(); editor!.action = site ? `/locations/${site.id}` : '/locations';
    input('name')!.value = site?.name ?? ''; input('address')!.value = site?.address ?? ''; input('operatingStatus')!.value = site?.operatingStatus ?? 'active';
    document.querySelector('[data-address-results]')!.replaceChildren();
    document.querySelector('[data-location-feedback]')!.textContent = '';
    setupPicker();
    picker!.setView(map.getCenter(), Math.min(map.getZoom(), 15));
    if (point) { place(point.lat, point.lng, false); picker!.setView(point, Math.max(13, map.getZoom())); }
    else if (site?.latitude !== null && site?.latitude !== undefined && site.longitude !== null) place(site.latitude, site.longitude);
    input('name')!.focus();
  };
  const editDevice = (site: MappedLocation, device?: MappedDevice) => {
    if (!show(device ? `Edit ${device.name}` : `Add device at ${site.name}`, 'device')) return;
    deviceEditor!.reset(); deviceEditor!.action = device ? `/devices/${device.id}` : '/devices';
    field(deviceEditor!, 'name').value = device?.name ?? '';
    field(deviceEditor!, 'serial').value = device?.serial ?? ''; field(deviceEditor!, 'serial').disabled = !!device;
    field(deviceEditor!, 'model').disabled = !!device; if (device) field(deviceEditor!, 'model').value = device.model;
    const select = field(deviceEditor!, 'locationId') as HTMLSelectElement; select.replaceChildren();
    for (const location of locations) select.add(new Option(location.name, location.id));
    select.value = device?.locationId ?? site.id; field(deviceEditor!, 'name').focus();
  };
  const post = async (url: string, data: URLSearchParams) => {
    const response = await fetch(url, { method: 'POST', headers: { Accept: 'application/json' }, body: data, signal: AbortSignal.timeout(10000) });
    if (!response.headers.get('content-type')?.includes('application/json')) throw new Error('Session expired or action not permitted. Reload and try again.');
    const result = await response.json() as { ok?: boolean; error?: string };
    if (!response.ok || !result.ok) throw new Error(result.error || 'Unable to save changes');
    document.body.dispatchEvent(new CustomEvent('locationschanged'));
  };
  const deleteItem = async (kind: 'locations' | 'devices', id: string, name: string) => {
    if (!canSwitch() || !window.confirm(`Delete ${name}? ${kind === 'devices' ? 'Its credential will stop working. History will be preserved.' : 'Move or delete its devices first. History will be preserved.'}`)) return;
    setBusy(true);
    try {
      await post(`/${kind}/${id}/delete`, new URLSearchParams({ _csrf: input('_csrf')!.value }));
      dirty = false; setBusy(false); close(); message.textContent = 'Deleted.';
    } catch (error) {
      const detail = error instanceof Error ? error.message : 'Unable to delete';
      if (manager?.open) errorBox!.textContent = detail; else message.textContent = detail;
    } finally { setBusy(false); }
  };
  const manageDevices = (site: MappedLocation) => {
    if (!show(`Devices at ${site.name}`, 'list')) return;
    deviceList!.replaceChildren(button('Add device', () => editDevice(site)));
    for (const device of devices.filter(device => device.locationId === site.id)) {
      const row = document.createElement('article'); row.className = 'map-device-row';
      const status = text('small', deviceStatus(device)); status.dataset.mappedDeviceStatus = device.id;
      row.append(text('strong', device.name), status);
      const actions = document.createElement('div'); actions.className = 'map-actions';
      const details = document.createElement('a'); details.href = `/devices/${device.id}`; details.textContent = 'Details';
      actions.append(button('Edit / move', () => editDevice(site, device)), button('Delete device', () => void deleteItem('devices', device.id, device.name)), details);
      row.append(actions); deviceList!.append(row);
    }
    if (!devices.some(device => device.locationId === site.id)) deviceList!.append(text('p', 'No devices at this location.'));
    deviceList!.querySelector('button')?.focus();
  };
  const siteActions = (site: MappedLocation) => {
    const popup = document.createElement('div'); popup.className = 'map-popup-actions';
    popup.append(text('strong', site.name), text('p', site.address || 'Address not specified'), siteStatus(site));
    if (manager) popup.append(button('Edit address / status', () => editLocation(site)), button('Add device here', () => editDevice(site)), button('Manage devices', () => manageDevices(site)), button('Delete location', () => void deleteItem('locations', site.id, site.name)));
    else {
      for (const device of devices.filter(device => device.locationId === site.id)) {
        const status = text('small', deviceStatus(device)); status.dataset.mappedDeviceStatus = device.id;
        popup.append(text('strong', device.name), status);
      }
    }
    return popup;
  };
  map.on('popupopen', event => {
    popupOpen = true;
    const element = event.popup.getElement(), content = event.popup.getContent();
    if (!element) return;
    const focusTarget = content instanceof HTMLElement ? popupFocus.get(content) : undefined;
    popupReturnFocus = focusTarget ?? (() => mapElement);
    const dismiss = () => {
      map.closePopup(event.popup);
      const target = focusTarget?.();
      (target?.isConnected ? target : mapElement).focus({ preventScroll: true });
    };
    // Leaflet's map keyboard handler stops listening when focus enters the popup.
    element.onkeydown = keyboard => {
      if (keyboard.key !== 'Escape') return;
      keyboard.preventDefault(); keyboard.stopPropagation(); dismiss();
    };
    const closeButton = element.querySelector<HTMLElement>('.leaflet-popup-close-button');
    if (closeButton) closeButton.onclick = dismiss;
    element.querySelector<HTMLElement>('button,a')?.focus();
  });
  map.on('popupclose', () => { popupOpen = false; });
  if (editor) {
    const readCoordinates = () => {
      const lat = input('latitude')!.value, lng = input('longitude')!.value;
      if (lat !== '' && lng !== '' && Number.isFinite(Number(lat)) && Number.isFinite(Number(lng)) && Math.abs(Number(lat)) <= 90 && Math.abs(Number(lng)) <= 180) place(Number(lat), Number(lng)); else clearPin();
    };
    document.querySelector('[data-map-add]')!.addEventListener('click', () => editLocation(null));
    document.querySelector('[data-map-close]')!.addEventListener('click', close);
    manager!.addEventListener('cancel', event => { event.preventDefault(); close(); });
    manager!.addEventListener('keydown', event => { if (event.key === 'Escape') { event.preventDefault(); close(); } });
    for (const form of [editor, deviceEditor!]) {
      form.addEventListener('input', () => { dirty = true; }); form.addEventListener('change', () => { dirty = true; });
      form.addEventListener('submit', async event => {
        event.preventDefault(); if (busy) return; setBusy(true); errorBox!.textContent = '';
        const submit = form.querySelector<HTMLButtonElement>('button[type="submit"]')!; submit.disabled = true;
        try {
          const data = new URLSearchParams(); new FormData(form).forEach((value, key) => { if (typeof value === 'string') data.set(key, value); });
          await post(form.action, data); dirty = false; setBusy(false); close(); message.textContent = 'Saved.';
        } catch (error) { errorBox!.textContent = error instanceof Error ? error.message : 'Unable to save'; }
        finally { setBusy(false); submit.disabled = false; }
      });
    }
    for (const name of ['latitude', 'longitude']) input(name)!.addEventListener('change', readCoordinates);
    map.on('click', event => {
      const menu = document.createElement('div'); menu.className = 'map-popup-actions';
      menu.append(button('Add location here', () => editLocation(null, event.latlng)));
      L.popup().setLatLng(event.latlng).setContent(menu).openOn(map);
    });
    document.querySelector('[data-clear-position]')!.addEventListener('click', () => { if (busy) return; clearPin(); input('latitude')!.value = ''; input('longitude')!.value = ''; dirty = true; message.textContent = 'Pin cleared. Save to remove the stored position.'; document.querySelector('[data-location-feedback]')!.textContent = 'Pin cleared. Save to remove the stored position.'; });
    document.querySelector('[data-current-position]')!.addEventListener('click', () => {
      if (!navigator.geolocation) { errorBox!.textContent = 'Position is unavailable; choose a point on the map.'; return; }
      const requested = generation;
      navigator.geolocation.getCurrentPosition(position => { if (requested === generation && manager!.open && !busy) { place(position.coords.latitude, position.coords.longitude); dirty = true; } }, () => { if (requested === generation && manager!.open && !busy) errorBox!.textContent = 'Position unavailable or permission denied. Choose a point on the map.'; }, { timeout: 10000 });
    });
    document.querySelector<HTMLButtonElement>('[data-address-search]')!.addEventListener('click', async event => {
      const button = event.currentTarget as HTMLButtonElement;
      const results = document.querySelector<HTMLElement>('[data-address-results]')!;
      const address = input('address')!.value.trim(), requested = generation;
      if (!address) { results.textContent = 'Enter an address to search.'; return; }
      button.disabled = true; results.textContent = 'Searching…';
      try {
        const response = await fetch('/locations/search', { method: 'POST', body: new URLSearchParams({ q: address, _csrf: input('_csrf')!.value }), signal: AbortSignal.timeout(10000) });
        const data = await response.json() as { results?: { label: string; latitude: number; longitude: number }[]; error?: string };
        if (requested !== generation || busy) return;
        if (!response.ok) throw new Error(data.error || 'Address search unavailable');
        results.replaceChildren();
        for (const result of data.results ?? []) {
          const choice = document.createElement('button'); choice.type = 'button'; choice.className = 'address-result'; choice.textContent = result.label;
          choice.onclick = () => { input('address')!.value = result.label.slice(0, 250); place(result.latitude, result.longitude); dirty = true; results.replaceChildren(text('p', 'Address selected. Review and save.')); };
          results.append(choice);
        }
        if (!data.results?.length) results.textContent = 'No matches. Try a city and street, or choose a point on the map.';
      } catch (error) { if (requested === generation && !busy) results.textContent = error instanceof Error ? error.message : 'Address search unavailable'; }
      finally { button.disabled = false; }
    });
  }
  let lastData = '', initial = mapElement.dataset.initialLocation;
  let accessRevision: string | undefined, accessEpoch = 0, accessEnded = false;
  const clearAccess = () => {
    accessEpoch++; generation++; initial = ''; lastData = ''; fitted = false;
    map.closePopup(); manager?.close(); clearPin();
    editor?.reset(); deviceEditor?.reset(); deviceList?.replaceChildren(); dirty = false;
    locations = []; devices = []; markers.clearLayers();
    document.querySelector('[data-location-cards]')?.replaceChildren();
    document.querySelector('[data-fleet-summary]')!.textContent = '—';
  };
  const refresh = async () => {
    if (disposed || accessEnded || document.hidden) return;
    const epoch = accessEpoch;
    try {
      const response = await fetch('/locations/map', { signal: AbortSignal.timeout(8000) });
      if (disposed || accessEnded || epoch !== accessEpoch) return;
      if (response.status === 401 || response.status === 403 || (response.redirected && new URL(response.url).pathname === '/login')) {
        clearAccess(); message.textContent = 'Map access ended. Reload to sign in or check your permissions.'; return;
      }
      if (!response.ok || !response.headers.get('content-type')?.includes('application/json')) throw new Error('Session expired');
      const data = await response.json() as { locations: MappedLocation[]; devices: MappedDevice[] };
      if (disposed || accessEnded || epoch !== accessEpoch) return;
      devices = data.devices;
      if (manager?.open || popupOpen) {
        // Update text only while an operator is using controls; preserve their draft and focus.
        document.querySelectorAll<HTMLElement>('[data-site-status]').forEach(node => {
          const site = data.locations.find(site => site.id === node.dataset.siteStatus);
          node.textContent = site ? statusText(site) : 'Location removed';
        });
        document.querySelectorAll<HTMLElement>('[data-mapped-device-status]').forEach(node => {
          const device = devices.find(device => device.id === node.dataset.mappedDeviceStatus);
          node.textContent = device ? deviceStatus(device) : 'Device removed';
        });
        return;
      }
      const serialized = JSON.stringify(data);
      if (serialized !== lastData) { locations = data.locations; render(); lastData = serialized; }
      if (initial) { const site = locations.find(site => site.id === initial); initial = ''; if (site && manager) editLocation(site); }
      if (!pin && !manager?.open) message.textContent = `Status updated ${new Date().toLocaleTimeString()}. Select a location to view its devices.`;
    } catch { if (!disposed && !accessEnded && epoch === accessEpoch) message.textContent = 'Status could not refresh; displayed counts may be out of date. Reload to retry or sign in.'; }
  };
  const resize = new ResizeObserver(() => map.invalidateSize({ pan: false })); resize.observe(mapElement);
  document.addEventListener('device-management-changed', () => {
    // A detail dialog can open above the location's device list. Close that stale list.
    if (manager?.open && deviceList && !deviceList.hidden) close();
    void refresh();
  });
  void refresh();
  document.addEventListener('fleet-events', event => {
    const snapshot = (event as CustomEvent<{accessRevision: string}>).detail;
    if (accessEnded) return;
    if (accessRevision !== snapshot.accessRevision) {
      // Draft/focus preservation must never retain data from an old access scope.
      const initialSelection = accessRevision === undefined ? mapElement.dataset.initialLocation : '';
      clearAccess();
      initial = initialSelection;
      accessRevision = snapshot.accessRevision;
    }
    if(!manager?.open && !popupOpen)void refresh();
  });
  document.addEventListener('fleet-access-ended', () => {
    accessEnded = true; clearAccess(); message.textContent = 'Session ended. Reload to sign in.';
  });
  const timer = window.setInterval(() => void refresh(), 15000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) void refresh(); });
  window.addEventListener('pagehide', () => { disposed = true; clearInterval(timer); resize.disconnect(); picker?.remove(); map.remove(); });
  window.addEventListener('pageshow', event => { if (event.persisted) location.reload(); });
}
