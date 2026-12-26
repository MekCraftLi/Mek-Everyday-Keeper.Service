import { esc, fmtNumRaw as n, numUnit, hourToHHMM } from '../util/format.js';
import { mountChart, palette, baseChartOption, axisStyle } from './echarts-theme.js';
import { point, arc, clamp, readings } from './instruments.js';

// Same piecewise low-load regime as predictSteadyPowerW in thermostat_model.go.
export function steadyPower(ols, dt) {
  if (dt < ols.low_load_threshold_dt) return dt <= 0 ? 5 : Math.max(10, 5 + 6*dt);
  return Math.max(50, ols.intercept_w + ols.slope_w_per_c*dt);
}

export function phaseChart(ols, live) {
  const p = palette();
  const bins = ols.dt_buckets || [];
  if (ols.intercept_w == null || ols.slope_w_per_c == null) {
    document.getElementById('phase').innerHTML = '<div class="empty-line">暂无拟合数据</div>';
    return;
  }
  const current = live.delta_t != null && live.predicted_steady_w != null && live.actual_power_w != null;
  const temps = bins.map(b=>b.avg_dt ?? b.dt_center);
  if (current) temps.push(live.delta_t);
  const low = Math.floor(Math.min(...temps,10)) - 1;
  const high = Math.ceil(Math.max(...temps,22)) + 1;
  const x = Array.from({length:121},(_,i)=>low + i*(high-low)/120);
  const curve = x.map(dt=>[dt,steadyPower(ols,dt)]);
  const error = ols.rmse_w || 0;
  const band = curve.map(([dt,w])=>[dt,w+error]).concat(curve.slice().reverse().map(([dt,w])=>[dt,Math.max(0,w-error)]));
  const dot = [live.delta_t,live.actual_power_w];
  const topRaw = Math.max(
    ...curve.map(pt => pt[1]),
    ...bins.map(b => b.mean_power_w || 0),
    current ? live.actual_power_w : 0
  ) + error + 60;
  const yStep = topRaw <= 900 ? 300 : topRaw <= 1600 ? 400 : 500;
  const yTop = Math.ceil(topRaw / yStep) * yStep;
  mountChart('phase',baseChartOption({
    grid:{left:47,right:22,top:34,bottom:34},
    tooltip:{...baseChartOption().tooltip,trigger:'item',formatter:pt=>{
      const [dt,w,count] = pt.value;
      return `${pt.seriesName}<br>ΔT ${n(dt,2)} °C　${n(w,1)} W${count ? '<br>样本 '+count : ''}`;
    }},
    xAxis:{...axisStyle(),type:'value',min:low,max:high,splitNumber:6,
      axisLabel:{...axisStyle().axisLabel,formatter:v=>v+'°',hideOverlap:true}},
    yAxis:{...axisStyle(),type:'value',name:'W',nameGap:10,nameTextStyle:{color:p.fg3},min:0,max:yTop,interval:yStep},
    series:[
      {type:'custom',silent:true,data:[0],renderItem:(_,api)=>({
        type:'polygon',shape:{points:band.map(v=>api.coord(v))},
        style:{fill:new echarts.graphic.LinearGradient(0,0,1,0,[
          {offset:0,color:p.shadow+'10'},{offset:1,color:p.shadow+'52'}])},
      })},
      {name:'稳态预测',type:'line',data:curve,showSymbol:false,lineStyle:{color:p.shadow,width:2.5}},
      {name:'分桶均值',type:'scatter',itemStyle:{color:p.live,opacity:.92,borderColor:p.bgPanel,borderWidth:2},
        symbolSize:v=>Math.max(9,Math.min(22,Math.sqrt(v[2]))),data:bins.map((b,i)=>[temps[i],b.mean_power_w,b.count])},
      {name:'实时残差',type:'line',showSymbol:false,lineStyle:{color:p.loadAc,type:'dashed',width:2},
        data:current ? [[live.delta_t,live.predicted_steady_w],dot] : []},
      {name:'当前实测',type:matchMedia('(prefers-reduced-motion: reduce)').matches?'scatter':'effectScatter',
        symbolSize:14,itemStyle:{color:p.loadAc,shadowBlur:15,shadowColor:p.loadAc,borderColor:p.fg1,borderWidth:2},
        data:current ? [dot] : [],z:8},
    ],
  }));
}

export function decayChart(rc) {
  const p = palette();
  const curves = [
    ['蓄热后',p.loadAc,rc.long_heat_drop_2h_c,rc.long_heat_drop_3h_c],
    ['短时制热',p.shadow,rc.short_heat_drop_2h_c,null],
  ];
  const episodes = (rc.coast_episodes || []).flatMap(ep=>
    [[15,ep.spike_15m_c],[120,ep.drop_120m_c],[180,ep.drop_180m_c]]
      .filter(([,v])=>v!=null).map(([t,v])=>[t,t===15 ? v:-v]));
  const peak = rc.avg_post_off_spike_15m_c;
  if (!episodes.length && peak==null && !curves.some(row=>row[2]!=null)) {
    document.getElementById('decay').innerHTML = '<div class="empty-line">等待关机后的温度采样</div>';
    return;
  }
  mountChart('decay',baseChartOption({
    grid:{top:30,right:28,bottom:28,left:36},
    tooltip:{...baseChartOption().tooltip,trigger:'item',formatter:pt=>
      `${pt.seriesName} · ${pt.value[0]} 分钟<br>温变 ${n(pt.value[1],1,{signed:true})} °C`},
    xAxis:{...axisStyle(),type:'value',min:0,max:180,interval:30,axisLabel:{...axisStyle().axisLabel,formatter:v=>v+'m',hideOverlap:true}},
    yAxis:{...axisStyle(),type:'value',name:'°C',nameTextStyle:{color:p.fg3}},
    series:[...curves.map(([name,color,d2,d3])=>({
      name,type:'line',symbolSize:7,itemStyle:{color},lineStyle:{width:2,color},
      data:d2 == null ? [] : [[0,0],[120,-d2],...(d3==null?[]:[[180,-d3]])],
    })),
    {name:'关机样本',type:'scatter',symbolSize:6,itemStyle:{color:p.fg2,opacity:.45},data:episodes},
    {name:'盘管余热',type:'line',lineStyle:{color:p.warn,type:'dashed'},itemStyle:{color:p.warn},symbolSize:9,
      data:peak==null?[]:[[0,0],[15,peak]],markArea:{silent:true,itemStyle:{color:p.warn+'20'},data:[[{xAxis:0},{xAxis:15}]]}},
    ],
  }));
}

// Outer arc = policy window, the other rings share a clockwise hourly axis.
export function activityClock(profile,policy) {
  const hours = profile.hourly || [];
  if (!hours.length) return '<div class="empty-line">暂无作息记录</div>';
  const start = policy.work_window_start_hour;
  const end = policy.planned_work_end_hour;
  const temps = hours.map(h=>h.avg_outdoor_temp_c).filter(t=>t!=null);
  const min = Math.min(...temps);
  const span = Math.max(1,Math.max(...temps)-min);
  const slice = (radius,angle,color,ratio)=>`<path d="${arc(158,158,radius,angle+1,angle+14)}" stroke="${color}" stroke-width="15" opacity="${.08+.92*clamp(ratio)}"/>`;
  return `<div class="cycle-layout"><svg class="cycle" viewBox="0 0 316 316" role="img" aria-label="工作、设备活跃、空调与室外温度">
    <circle cx="158" cy="158" r="128" stroke="var(--rule-2)" fill="none" stroke-width="4"/>
    <path d="${arc(158,158,128,start*15,(end+(end<start?24:0))*15)}" fill="none" stroke="var(--sleep)" stroke-width="4" stroke-linecap="round"/>
    ${hours.map(h=>{
      const a = h.hour*15;
      const [x,y] = point(158,158,148,a);
      return `<g fill="none" data-hour="${h.hour}">
        ${slice(110,a,'var(--v-live)',h.pc_active_min_day/60)}
        ${slice(90,a,'var(--load-ac)',h.ac_on_pct/100)}
        ${slice(70,a,'var(--v-shadow)',h.avg_outdoor_temp_c==null ? 0 : 1-.8*(h.avg_outdoor_temp_c-min)/span)}
        <path d="${arc(158,158,92,a,a+15)}" stroke="transparent" stroke-width="62"/>
        ${h.hour%3===0?`<text x="${x}" y="${y+4}" fill="var(--fg-3)" text-anchor="middle" font-size="12">${String(h.hour).padStart(2,'0')}</text>`:''}
      </g>`;
    }).join('')}
    <text x="158" y="155" text-anchor="middle" font-family="var(--font-mono)" font-size="24" fill="var(--fg-1)" id="cycle-time"></text>
    <text x="158" y="178" text-anchor="middle" font-size="12" fill="var(--fg-3)">小时均值</text>
  </svg><div class="cycle-readout">
    <span style="color:var(--sleep)">工作窗口</span><b>${hourToHHMM(start)} – ${hourToHHMM(end)}</b>
    <span class="st-live">电脑活跃</span><b id="cycle-pc"></b>
    <span style="color:var(--load-ac)">空调开启</span><b id="cycle-ac"></b>
    <span class="voice-shadow-txt">室外均温</span><b id="cycle-out"></b>
    <input type="range" min="0" max="23" step="1" aria-label="作息小时" id="cycle-hour">
  </div></div>`;
}

export function wireClock(root, profile) {
  const input = root.querySelector('#cycle-hour');
  if (!input) return;
  const pick = hour => {
    input.value = hour;
    const h = profile.hourly.find(row=>row.hour === hour);
    root.querySelector('#cycle-time').textContent = hourToHHMM(hour);
    root.querySelector('#cycle-pc').textContent = n(h?.pc_active_min_day,1)+' 分';
    root.querySelector('#cycle-ac').textContent = n(h?.ac_on_pct,1)+'%';
    root.querySelector('#cycle-out').textContent = n(h?.avg_outdoor_temp_c,1)+' °C';
    root.querySelectorAll('[data-hour]').forEach(g=>g.classList.toggle('selected',+g.dataset.hour===hour));
  };
  pick(new Date().getHours());
  input.oninput = () => pick(+input.value);
  root.querySelectorAll('[data-hour]').forEach(el=>el.onpointerenter = el.onclick = () => pick(+el.dataset.hour));
}

export function tuner(matrix) {
  if (!matrix.length) return '<div class="empty-line">暂无温度方案</div>';
  const maxCost = Math.max(1,...matrix.map(r=>r.monthly_rmb_optimal));
  return `<div id="tune-output"></div><div class="steps">
    ${matrix.map((r,i)=>`<button data-step="${i}" aria-label="${r.target_temp_c} 度">
      <i style="height:${clamp(r.monthly_rmb_optimal/maxCost)*100}%;--hue:${198-i*19}deg"></i>
      <span>${r.target_temp_c}</span></button>`).join('')}
    </div>
    <input id="temperature" type="range" min="0" max="${matrix.length-1}" step="1" aria-label="预览温度">
    <div class="row"><span class="muted" id="tune-note"></span><button id="use-eco" class="btn btn-xs">用作经济档</button></div>`;
}

export function wireTuner(root, matrix, apply) {
  const slider = root.querySelector('#temperature');
  if (!slider) return;
  const pick = index => {
    const r = matrix[index];
    slider.value = index;
    slider.setAttribute('aria-valuetext', r.target_temp_c+' °C');
    root.querySelectorAll('[data-step]').forEach(btn=>btn.setAttribute('aria-pressed',+btn.dataset.step===index));
    root.querySelector('#tune-output').innerHTML = `<div class="row"><strong class="readout">${numUnit(r.target_temp_c,'°C',1)}</strong>
      <span class="muted">ΔT ${n(r.delta_t,1)} °C　${esc(r.cop_regime)}</span></div>
      ${readings([['稳态',numUnit(r.predicted_steady_w,'W')],['月费','¥'+n(r.monthly_rmb_optimal,1)],['较经济档',n(r.delta_vs_eco_month_rmb,1,{signed:true})+'元','load-ac']])}`;
    root.querySelector('#tune-note').textContent = `¥${n(r.rmb_per_hour,2)}/h · ¥${n(r.daily_rmb_optimal,2)}/天`;
  };
  pick(Math.max(0,matrix.findIndex(r=>r.recommended)));
  slider.oninput = () => pick(+slider.value);
  root.querySelectorAll('[data-step]').forEach(btn=>btn.onpointerenter = btn.onfocus = btn.onclick = ()=>pick(+btn.dataset.step));
  root.querySelector('#use-eco').onclick = ()=>apply(matrix[+slider.value].target_temp_c);
}
