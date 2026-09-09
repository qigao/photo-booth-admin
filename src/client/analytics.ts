interface AnalysisMetrics { revenueMinor: number; refundMinor: number; netMinor: number; refunds: number; payments: number; onlineMs: number; offlineMs: number; unknownMs: number; faultMs: number; }
interface Analysis { filters: { from: string; to: string; currency: string; source: string; period: string }; revenueMinor: number; refundMinor: number; netMinor: number; refunds: number; payments: number;
  rows: (AnalysisMetrics & { id: string; name: string; faultPeriods: number })[]; buckets: (AnalysisMetrics & { label: string })[];
}
const analysisRoot = document.querySelector<HTMLElement>('[data-analytics]');
if (analysisRoot) {
  let data = JSON.parse(document.getElementById('analytics-data')!.textContent!) as Analysis;
  const form = analysisRoot.querySelector<HTMLFormElement>('[data-analytics-filters]')!;
  const status = analysisRoot.querySelector<HTMLElement>('[data-analysis-status]')!;
  const charts = new Map<string, import('echarts').ECharts>();
  const observers: ResizeObserver[] = [];
  const hours = (value: number) => Number((value / 3_600_000).toFixed(2));
  const sum = (key: 'onlineMs' | 'offlineMs' | 'unknownMs' | 'faultMs') => data.rows.reduce((total, row) => total + row[key], 0);
  const draw = (key: string, option: import('echarts').EChartsOption) => {
    if (typeof echarts === 'undefined') return;
    let chart = charts.get(key);
    if (!chart) {
      const element = analysisRoot.querySelector<HTMLElement>(`[data-chart="${key}"]`)!;
      chart = echarts.init(element, undefined, { renderer: 'canvas' }); charts.set(key, chart);
      const observer = new ResizeObserver(() => chart?.resize()); observer.observe(element); observers.push(observer);
    }
    chart.setOption({ animation: false, aria: { enabled: true }, color: ['#527044','#ce8652','#bcc3b4','#b65757'],
      tooltip: { trigger: 'axis', renderMode: 'richText' }, grid: { left: 70, right: 24, top: 40, bottom: 70 }, ...option }, true);
  };
  const render = () => {
    const currency = data.filters.currency;
    analysisRoot.querySelectorAll('[data-currency-heading]').forEach(node => { node.textContent = `${node.getAttribute('data-currency-heading')} (${currency})`; });
    const money = (minor: number) => new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(minor / 100);
    analysisRoot.querySelectorAll<HTMLInputElement>('[data-period]').forEach(input => { input.checked = input.value === data.filters.period; });
    const values = { refunds: money(data.refundMinor), net: money(data.netMinor), revenue: new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(data.revenueMinor / 100), payments: String(data.payments),
      uptime: sum('onlineMs') + sum('offlineMs') ? `${(100 * sum('onlineMs') / (sum('onlineMs') + sum('offlineMs'))).toFixed(1)}%` : 'No observations', faults: String(hours(sum('faultMs'))) };
    for (const [key,value] of Object.entries(values)) analysisRoot.querySelector<HTMLElement>(`[data-analysis-kpi="${key}"]`)!.textContent = value;
    analysisRoot.querySelector<HTMLElement>('[data-analysis-context]')!.textContent = `${data.filters.source === 'simulation' ? 'SIMULATED DATA' : 'DEVICE-REPORTED DATA'} · ${data.filters.from} – ${data.filters.to} · ${currency} · ${data.filters.period} · ${data.rows.length} devices`;
    const labels = data.buckets.map(bucket => bucket.label);
    const xAxis = { type: 'category' as const, data: labels, axisLabel: { rotate: labels.length > 12 ? 35 : 0 } };
    draw('revenue', { xAxis, yAxis: { type: 'value', name: currency }, legend: { data: ['Payments','Refunds','Net'] }, series: [
      { name: 'Payments', type: 'bar', data: data.buckets.map(b => b.revenueMinor / 100) },
      { name: 'Refunds', type: 'bar', data: data.buckets.map(b => b.refundMinor / 100) },
      { name: 'Net', type: 'line', itemStyle: { color: '#335581' }, showSymbol: labels.length < 40, data: data.buckets.map(b => b.netMinor / 100) },
    ] });
    const top = data.rows.slice(0, 20);
    draw('devices', { xAxis: { type: 'category', data: top.map(row => row.name), axisLabel: { rotate: 25, width: 110, overflow: 'truncate' } }, yAxis: { type: 'value', name: currency }, legend: { data: ['Payments','Refunds'] }, series: [{ name: 'Payments', type: 'bar', data: top.map(row => row.revenueMinor / 100) }, { name: 'Refunds', type: 'bar', data: top.map(row => row.refundMinor / 100) }] });
    draw('availability', { xAxis, yAxis: { type: 'value', name: 'Device-hours' }, legend: { data: ['Online','Offline','Unknown'] }, series: [
      { name: 'Online', type: 'bar', stack: 'time', data: data.buckets.map(b => hours(b.onlineMs)) },
      { name: 'Offline', type: 'bar', stack: 'time', data: data.buckets.map(b => hours(b.offlineMs)) },
      { name: 'Unknown', type: 'bar', stack: 'time', data: data.buckets.map(b => hours(b.unknownMs)) },
    ] });
    const faulty = [...data.rows].sort((a,b) => b.faultMs-a.faultMs).slice(0,20);
    draw('faults', { xAxis: { type: 'category', data: faulty.map(row => row.name), axisLabel: { rotate: 25, width: 110, overflow: 'truncate' } }, yAxis: { type: 'value', name: 'Fault hours' }, series: [{ name: 'Fault hours', type: 'bar', itemStyle: { color: '#b65757' }, data: faulty.map(row => hours(row.faultMs)) }] });
    const table = (selector: string, rows: (string | number)[][]) => {
      const body = analysisRoot.querySelector<HTMLElement>(selector)!; body.replaceChildren();
      for (const cells of rows) { const row = document.createElement('tr'); for (const value of cells) { const cell = document.createElement('td'); cell.textContent = String(value); row.append(cell); } body.append(row); }
    };
    table('[data-analysis-rows]', data.rows.map(row => [row.name, (row.revenueMinor / 100).toFixed(2), (row.refundMinor / 100).toFixed(2), (row.netMinor / 100).toFixed(2), row.payments, row.refunds, hours(row.onlineMs), hours(row.offlineMs), hours(row.unknownMs), hours(row.faultMs), row.faultPeriods]));
    table('[data-analysis-periods]', data.buckets.map(row => [row.label, (row.revenueMinor / 100).toFixed(2), (row.refundMinor / 100).toFixed(2), (row.netMinor / 100).toFixed(2), row.payments, row.refunds, hours(row.onlineMs), hours(row.offlineMs), hours(row.unknownMs), hours(row.faultMs)]));
    status.textContent = typeof echarts === 'undefined' ? 'Charts unavailable. Use the data tables below.' : data.payments || data.refunds || sum('onlineMs') ? 'Analysis updated.' : 'No payment or online observations for these filters. Unknown time is not treated as downtime.';
  };
  const periodButtons = analysisRoot.querySelectorAll<HTMLInputElement>('[data-period]');
  periodButtons.forEach(input => input.addEventListener('change', () => {
    if (!input.checked) return;
    if (!form.checkValidity()) {
      periodButtons.forEach(button => { button.checked = button.value === data.filters.period; });
      form.reportValidity(); return;
    }
    form.requestSubmit();
  }));
  let request: AbortController | undefined;
  form.addEventListener('submit', async event => {
    event.preventDefault(); request?.abort(); request = new AbortController();
    const params = new URLSearchParams(); new FormData(form).forEach((value,key) => { if (typeof value === 'string') params.set(key,value); });
    const focusedPeriod = Array.from(periodButtons).find(input => input === document.activeElement);
    const fields = form.querySelector('fieldset')!; fields.disabled = true; periodButtons.forEach(input => { input.disabled = true; }); status.textContent = 'Updating analysis…';
    try {
      const response = await fetch('/analytics/data?' + params, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(15000)]) });
      if (response.redirected || !response.headers.get('content-type')?.includes('application/json')) throw new Error('Reload to check your session.');
      const result = await response.json() as Analysis & { error?: string };
      if (!response.ok) throw new Error(result.error || 'Analysis unavailable');
      data = result; render(); history.replaceState(null, '', '/analytics?' + params);
    } catch (error) { periodButtons.forEach(input => { input.checked = input.value === data.filters.period; }); status.textContent = `${error instanceof Error ? error.message : 'Unable to update.'} Charts still show the previous selection.`; }
    finally {
      fields.disabled = false; periodButtons.forEach(input => { input.disabled = false; });
      if (focusedPeriod && document.activeElement === document.body) {
        Array.from(periodButtons).find(input => input.checked)?.focus({ preventScroll: true });
      }
    }
  });
  window.addEventListener('pagehide', () => { request?.abort(); observers.forEach(observer => observer.disconnect()); observers.length = 0; charts.forEach(chart => chart.dispose()); charts.clear(); });
  window.addEventListener('pageshow', event => { if (event.persisted) render(); });
  render();
}
