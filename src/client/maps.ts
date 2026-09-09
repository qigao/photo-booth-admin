interface MappedLocation {
  id: string; name: string; address: string; latitude: number | null; longitude: number | null;
  operatingStatus: 'active' | 'maintenance' | 'inactive'; total: number; online: number; offline: number; attention: number; unknown: number;
}

const mapElement = document.querySelector<HTMLElement>('[data-location-map]');
if (mapElement && typeof L !== 'undefined') {
  const map = L.map(mapElement, { scrollWheelZoom: false }).setView([20, 0], 2);
  const message = document.querySelector<HTMLElement>('[data-map-message]')!;
  const tiles = L.tileLayer(mapElement.dataset.tileUrl!, { maxZoom: 19, attribution: mapElement.dataset.attribution! }).addTo(map);
  tiles.on('tileerror', () => { message.textContent = 'Map tiles are unavailable. The location list and coordinate fields still work.'; });
  const markers = L.layerGroup().addTo(map);
  const editor = document.querySelector<HTMLFormElement>('[data-location-editor]');
  const input = (name: string) => editor?.elements.namedItem(name) as HTMLInputElement | null;
  let pin: import('leaflet').Marker | undefined;
  let fitted = false;
  let locations: MappedLocation[] = [];
  let disposed = false;
  const text = (tag: string, value: string) => { const node = document.createElement(tag); node.textContent = value; return node; };
  const state = (site: MappedLocation) => site.operatingStatus !== 'active' ? 'paused' : site.offline || site.attention ? 'attention' : site.total && site.online === site.total && !site.unknown ? 'online' : 'unknown';
  const statusText = (site: MappedLocation) => `${site.online}/${site.total} online · ${site.offline} offline/stale · ${site.attention} alerts · ${site.unknown} unknown`;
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
      content.append(link, text('small', site.address || 'Address not specified'), text('strong', site.operatingStatus), text('p', statusText(site)));
      const devices = document.createElement('a'); devices.href = `/devices?locationId=${site.id}`; devices.textContent = 'View devices →'; content.append(devices);
      if (site.latitude !== null && site.longitude !== null) {
        const point: import('leaflet').LatLngTuple = [site.latitude, site.longitude]; bounds.push(point);
        const symbol = state(site) === 'attention' ? '▲' : state(site) === 'paused' ? '■' : state(site) === 'online' ? '●' : '○';
        const marker = L.marker(point, { title: `${site.name}: ${statusText(site)}`, alt: site.name, icon: L.divIcon({ className: `location-pin status-${state(site)}`, html: symbol, iconSize: [30, 30], iconAnchor: [15, 15] }) });
        const popup = document.createElement('div'); popup.append(text('strong', site.name), text('p', site.address), text('p', statusText(site)), devices.cloneNode(true));
        marker.bindPopup(popup).addTo(markers);
        const focus = document.createElement('button'); focus.type = 'button'; focus.className = 'btn btn-ghost btn-sm'; focus.textContent = 'Show on map'; focus.onclick = () => { map.setView(point, 15); marker.openPopup(); mapElement.scrollIntoView({ block: 'nearest' }); }; content.append(focus);
      } else content.append(text('small', 'Not positioned'));
      cards.append(content);
    }
    if (!locations.length) cards.append(text('p', 'No locations yet. Add a venue to begin.'));
    if (focusedHref) Array.from(cards.querySelectorAll('a')).find(link => link.href === focusedHref)?.focus({ preventScroll: true });
    if (focusedLocation) Array.from(cards.querySelectorAll<HTMLElement>('[data-location-id]')).find(card => card.dataset.locationId === focusedLocation)?.querySelector('button')?.focus({ preventScroll: true });
    if (!fitted && bounds.length) { map.fitBounds(bounds, { maxZoom: 14, padding: [30, 30] }); fitted = true; }
    const sum = (key: 'total' | 'online' | 'offline' | 'attention') => locations.reduce((total, site) => total + site[key], 0);
    document.querySelector('[data-fleet-summary]')!.textContent = `${locations.length} locations · ${sum('total')} devices · ${sum('online')} online · ${sum('offline')} offline/stale · ${sum('attention')} hardware alerts`;
  };
  const place = (lat: number, lng: number, zoom = true) => {
    if (!editor) return;
    lng = L.latLng(lat, lng).wrap().lng;
    input('latitude')!.value = lat.toFixed(6); input('longitude')!.value = lng.toFixed(6);
    if (!pin) {
      pin = L.marker([lat, lng], { draggable: true, title: 'Selected location: drag to adjust', alt: 'Selected location' }).addTo(map);
      pin.on('dragend', () => { const position = pin!.getLatLng(); place(position.lat, position.lng, false); });
    } else pin.setLatLng([lat, lng]);
    if (zoom) map.setView([lat, lng], 15);
    fitted = true; message.textContent = 'Pin selected. Review the address, then save the location.';
  };
  if (editor) {
    const readCoordinates = () => {
      const lat = input('latitude')!.value, lng = input('longitude')!.value;
      if (lat !== '' && lng !== '' && Number.isFinite(Number(lat)) && Number.isFinite(Number(lng)) && Math.abs(Number(lat)) <= 90 && Math.abs(Number(lng)) <= 180) place(Number(lat), Number(lng));
    };
    readCoordinates();
    for (const name of ['latitude', 'longitude']) input(name)!.addEventListener('change', readCoordinates);
    map.on('click', event => place(event.latlng.lat, Math.max(-180, Math.min(180, event.latlng.wrap().lng)), false));
    document.querySelector('[data-clear-position]')!.addEventListener('click', () => { if (pin) map.removeLayer(pin); pin = undefined; input('latitude')!.value = ''; input('longitude')!.value = ''; message.textContent = 'Pin cleared. Save to remove the stored position.'; });
    document.querySelector('[data-current-position]')!.addEventListener('click', () => {
      if (!navigator.geolocation) { message.textContent = 'Position is unavailable; choose a point on the map.'; return; }
      navigator.geolocation.getCurrentPosition(position => place(position.coords.latitude, position.coords.longitude), () => { message.textContent = 'Position unavailable or permission denied. Choose a point on the map.'; }, { timeout: 10000 });
    });
    document.querySelector<HTMLButtonElement>('[data-address-search]')!.addEventListener('click', async event => {
      const button = event.currentTarget as HTMLButtonElement;
      const results = document.querySelector<HTMLElement>('[data-address-results]')!;
      const address = input('address')!.value.trim();
      if (!address) { results.textContent = 'Enter an address to search.'; return; }
      button.disabled = true; results.textContent = 'Searching…';
      try {
        const response = await fetch('/locations/search', { method: 'POST', body: new URLSearchParams({ q: address, _csrf: input('_csrf')!.value }), signal: AbortSignal.timeout(10000) });
        const data = await response.json() as { results?: { label: string; latitude: number; longitude: number }[]; error?: string };
        if (!response.ok) throw new Error(data.error || 'Address search unavailable');
        results.replaceChildren();
        for (const result of data.results ?? []) {
          const choice = document.createElement('button'); choice.type = 'button'; choice.className = 'address-result'; choice.textContent = result.label;
          choice.onclick = () => { input('address')!.value = result.label.slice(0, 250); place(result.latitude, result.longitude); results.replaceChildren(text('p', 'Address selected. Review and save.')); };
          results.append(choice);
        }
        if (!data.results?.length) results.textContent = 'No matches. Try a city and street, or choose a point on the map.';
      } catch (error) { results.textContent = error instanceof Error ? error.message : 'Address search unavailable'; }
      finally { button.disabled = false; }
    });
  }
  let lastData = '';
  const refresh = async () => {
    if (disposed || document.hidden) return;
    try {
      const response = await fetch('/locations/map', { signal: AbortSignal.timeout(8000) });
      if (!response.ok || !response.headers.get('content-type')?.includes('application/json')) throw new Error('Session expired');
      const data = await response.json() as { locations: MappedLocation[] };
      if (disposed) return;
      const serialized = JSON.stringify(data);
      if (serialized !== lastData) { locations = data.locations; render(); lastData = serialized; }
      if (!pin) message.textContent = `Status updated ${new Date().toLocaleTimeString()}. Select a location to view its devices.`;
    } catch { if (!disposed) message.textContent = 'Status could not refresh; displayed counts may be out of date. Reload to retry or sign in.'; }
  };
  const resize = new ResizeObserver(() => map.invalidateSize({ pan: false })); resize.observe(mapElement);
  void refresh();
  const timer = window.setInterval(() => void refresh(), 15000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) void refresh(); });
  window.addEventListener('pagehide', () => { disposed = true; clearInterval(timer); resize.disconnect(); map.remove(); });
  window.addEventListener('pageshow', event => { if (event.persisted) location.reload(); });
}
