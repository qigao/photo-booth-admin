# Location maps and operating status

Locations and Overview share a Leaflet map plus a textual fleet list. The map uses WGS84 latitude/longitude. Existing locations keep their original address, start Active, and have no coordinates until an administrator selects a pin. Unpositioned locations remain visible in the list and counts.

## Use

Left-click an empty map point and select **Add location here**. Left-click a location marker for **Edit address / status**, **Add device here**, **Manage devices**, and **Delete location**. These management controls are available on Locations only. Overview is read-only for every role: pan/zoom, marker status and textual status browsing, with no CRUD or management-navigation links. The **Add location** button and collapsible textual list provide keyboard alternatives; unpositioned locations have a Location actions button.

A native modal editor opens only when needed, locks the background and keeps keyboard focus inside. The location editor includes a small map: click to choose a point or drag its selection pin. The Devices page also opens Register Device in a modal instead of a permanent form. Search address, browser geolocation, manual coordinates and Clear pin remain available. Address text alone does not move a pin. Editing or closing a dirty form asks before discarding changes. During a save/delete request, editor controls and pin dragging are locked; late search/position results cannot overwrite submitted input. Save refreshes the map without leaving the page.

Manage devices lists the selected venue’s devices. Add a device with name, unique serial and model; edit its name or change Location to move it. Serial/model remain fixed after registration. Details links retain access to credential and diagnostic workflows. Devices use their venue’s coordinates; no independent device position is invented.

Delete actions require a confirmation naming the selected record. Device deletion removes it from active registry/maps, revokes its credential and disconnects MQTT/live detail access. Empty locations may be deleted; move or delete their active devices first. Both use archive timestamps so audit, diagnostics and existing references survive. Archived serials/location names remain reserved, and restoration is not implemented. Pending commands cannot be delivered to deleted devices and expire normally.

Set the location's operating status to Active, Maintenance or Inactive. This describes the venue and does not fabricate or override device telemetry. Overview shows workspace totals and each location's online/offline/alert counts. Map/list status refreshes every 5 seconds while visible, updating status text only while an action popup or editor is open so controls and drafts are not replaced. Markers have text and shape cues, and every location has a textual card and links to its device list. Old heartbeat data is treated as offline/stale after 30 seconds even if the runtime sweep has not executed.

Online counts represent connectivity. Hardware alerts count warning/fault reports only from currently online devices. Unknown includes never-connected devices or online devices without known health. Offline/stale devices do not continue reporting their previous health as current. Counts overlap where an online device has a hardware alert. Maintenance/inactive markers use their venue state, while cards continue to show actual device counts.

## Providers

Leaflet 1.9.4 JS, CSS and marker images are served locally from the pinned npm dependency. Default raster tiles are OpenStreetMap's standard HTTPS tiles, fetched by the browser with visible attribution and normal browser caching. No prefetch/offline download is implemented. Override `FRAME_MAP_TILE_URL` (XYZ template) and `FRAME_MAP_ATTRIBUTION` together for another Leaflet-compatible WGS84/Web Mercator provider. Attribution HTML is trusted operator configuration, never accepted from browser requests.

Address search defaults to Photon at `https://photon.komoot.io/api/`. Set `FRAME_GEOCODER_URL` to a compatible Photon API endpoint to switch or self-host without code changes. The server sends only an explicitly searched address, not workspace/device/session data. Requests identify FrameAdmin, are limited application-wide to one per 1.1 seconds, have a six-second timeout and 64 KiB response cap, and cache up to 100 result sets for 24 hours in memory. Results and coordinates are validated before returning at most five matches. Search requires admin role, session and CSRF. Public Photon availability is best effort; use a dedicated endpoint for a larger deployment.

The page exposes provider/network errors and retains manual coordinate entry and a textual list. The non-JavaScript fallback is read-only. Public map/search providers receive requested map areas or searched addresses; use an appropriate private provider for confidential addresses. Coordinate systems such as GCJ-02/BD-09 are not converted automatically; mainland-China-specific providers require a matching adapter and coordinate conversion before use.

References: [Leaflet reference](https://leafletjs.com/reference), [OSM tile policy](https://operations.osmfoundation.org/policies/tiles/), [Photon API and public-server terms](https://github.com/komoot/photon).

## Validation

Tests cover schema upgrade from the prior database with existing locations/devices/credentials, coordinate ranges/pairs, operational states, audit rollback, stale/unknown/alert aggregation, workspace isolation, role/CSRF checks, rendered map pages, and the Photon adapter against a local HTTP fixture. A public Paris search returned five valid results during implementation. Browser visual/drag/keyboard verification remains unavailable in the current environment.

Status text in open map popups and device lists refreshes from the backend without replacing controls or form drafts. Device Details opens the dedicated device workspace; each workspace operation opens its own modal. Simulator telemetry is labelled in map device lists and location summaries.
