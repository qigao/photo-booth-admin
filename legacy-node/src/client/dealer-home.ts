interface DealerChartData {
  filters: {currency:string};
  finance?: {
    trend: {period:string;grossMinor:number;refundMinor:number}[];
    locations: {name:string;grossMinor:number;refundMinor:number}[];
  };
}
(() => {
  const root = document.querySelector<HTMLElement>('[data-dealer-home]');
  const payload = document.getElementById('dealer-home-data');
  if (!root || !payload) return;
  const report = JSON.parse(payload.textContent || '{}') as DealerChartData;
  if (!report.finance || typeof echarts === 'undefined') return;
  const charts: import('echarts').ECharts[] = [];
  const observers: ResizeObserver[] = [];
  const draw = () => {
    if (charts.length) return;
    const finance = report.finance!;
    for (const key of ['trend','locations'] as const) {
      const element = root.querySelector<HTMLElement>(`[data-dealer-chart="${key}"]`);
      if (!element) continue;
      const rows = key === 'trend' ? finance.trend : finance.locations;
      const chart = echarts.init(element,undefined,{renderer:'canvas'});
      charts.push(chart);
      chart.setOption({animation:false,aria:{enabled:true},color:['#527044','#ce8652'],
        tooltip:{trigger:'axis',renderMode:'richText'},legend:{data:['Receipts','Refunds']},
        grid:{left:65,right:20,top:45,bottom:80},
        xAxis:{type:'category',data:rows.map(row=>'period' in row?row.period:row.name),axisLabel:{rotate:30,width:110,overflow:'truncate'}},
        yAxis:{type:'value',name:report.filters.currency},
        series:[{name:'Receipts',type:'bar',data:rows.map(row=>row.grossMinor/100)},{name:'Refunds',type:'bar',data:rows.map(row=>row.refundMinor/100)}],
      } satisfies import('echarts').EChartsOption);
      const observer = new ResizeObserver(()=>chart.resize()); observer.observe(element); observers.push(observer);
    }
    const status = root.querySelector<HTMLElement>('[data-dealer-chart-status]');
    if (status) status.textContent = 'Charts loaded. Exact values are available in the accompanying tables.';
  };
  window.addEventListener('pagehide',()=>{observers.splice(0).forEach(observer=>observer.disconnect());charts.splice(0).forEach(chart=>chart.dispose());});
  window.addEventListener('pageshow',event=>{if(event.persisted)draw();});
  draw();
})();
