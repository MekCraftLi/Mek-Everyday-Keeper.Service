import { esc, fmtNumRaw as n } from '../util/format.js';
import { mountChart, baseChartOption, axisStyle, palette } from './echarts-theme.js';
import { clamp } from './instruments.js';

export function loadFlow(stats, ac, daily) {
  const total = daily ? stats.consumed_24h_power : stats.latest_power_rate == null ? null : stats.latest_power_rate*1000;
  const air = daily ? ac.consumed_24h_kwh : ac.realtime_power_w;
  const unit = daily ? 'kWh' : 'W';
  const precision = daily ? 2 : 0;
  const mismatch = total == null || air == null || total < air;
  const fraction = mismatch || total <= 0 ? null : clamp(air/total);
  const values = [air, mismatch ? null : total-air];
  const branch = (i, color) => {
    if (fraction == null) return '';
    const share = i ? 1-fraction : fraction;
    const width = 74*share;
    if (width < .01) return '';
    const x = i ? 88+74*fraction : 88;
    const y = (i ? 181 : 67)-width/2;
    return `<path fill="url(#flow-${i})" d="M118 ${x} C242 ${x} 250 ${y} 388 ${y} v${width} C250 ${y+width} 242 ${x+width} 118 ${x+width}Z"/>
      <path stroke="${color}" opacity=".8" stroke-width="1.5" fill="none" d="M118 ${x+width/2} C242 ${x+width/2} 250 ${y+width/2} 388 ${y+width/2}" stroke-dasharray="3 8" class="flow-run"/>`;
  };
  return `<svg class="flow" viewBox="0 0 540 246" role="img" aria-label="全屋 ${n(total,precision)} ${unit}，空调 ${n(air,precision)} ${unit}">
    <defs>${['--load-ac','--v-shadow'].map((c,i)=>`<linearGradient id="flow-${i}">
      <stop stop-color="var(--v-live)" stop-opacity=".25"/><stop offset=".84" stop-color="var(${c})" stop-opacity=".66"/>
      <stop offset="1" stop-color="var(${c})" stop-opacity=".17"/></linearGradient>`).join('')}</defs>
    ${branch(0,'var(--load-ac)')}${branch(1,'var(--v-shadow)')}
    <path d="M116 88v74" stroke="var(--v-live)" stroke-width="5" stroke-linecap="round" opacity="${mismatch ? .2 : 1}"/>
    <g fill="var(--fg-2)" font-size="15">
      <text y="98">${daily ? '全屋日耗' : '全屋估算'}</text>
      <text y="134" fill="var(--fg-1)" font-family="var(--font-mono)" font-size="29" letter-spacing="-1">${n(total,precision)}</text>
      <text y="158">${unit}</text>
      ${values.map((v,i)=>`<g transform="translate(404 ${i ? 181 : 67})">
        <text y="-22">${i ? '其他电器' : '空调'}</text>
        <text y="8" font-size="24" font-family="var(--font-mono)" fill="var(${i ? '--v-shadow' : '--load-ac'})">${n(v,precision)}<tspan font-size="15"> ${unit}</tspan></text>
        <text y="33">${fraction == null ? '—' : n(100*(i ? 1-fraction : fraction),1)+'%'}</text>
      </g>`).join('')}
    </g></svg>
    <div class="flow-caption">${mismatch ? '采样缺失或不同步，暂不拆分' : daily ? '近 24 小时' : '表计均值与空调瞬时值'}</div>`;
}

export function dailyChart(daily, average) {
  const p = palette();
  if (!daily.some(d=>d.power_consumed != null || d.recharge_power > 0)) {
    document.getElementById('eng-daily-chart').innerHTML = '<div class="empty-line">暂无用电记录</div>';
    return;
  }
  const values = daily.map(d=>d.power_consumed);
  const peak = Math.max(0,...values);
  const colors = values.map(v=>v == null ? p.rule2 : v===peak ? p.loadAc : v>average ? p.shadow : p.live);
  const recharges = daily.flatMap((d,i)=>d.recharge_power>0 || d.recharge_balance>0 ?
    [{coord:[i,d.power_consumed || 0],name:'充值'}] : []);
  return mountChart('eng-daily-chart',baseChartOption({
    grid:{left:34,right:14,top:38,bottom:35},
    tooltip:{...baseChartOption().tooltip,formatter:pts=>{
      const d = daily[pts[0].dataIndex];
      const topup = d.recharge_power>0 || d.recharge_balance>0;
      return `${esc(d.date)}<br>用电　${n(d.power_consumed,2)} kWh<br>费用　¥${n(d.balance_consumed,2)}${topup ? '<br>充值　+'+n(d.recharge_power,1)+' kWh' : ''}`;
    }},
    xAxis:{type:'category',data:daily.map(d=>d.date.slice(5)),...axisStyle(),
      axisLabel:{color:p.fg3,hideOverlap:true,fontSize:11}},
    yAxis:{type:'value',...axisStyle(),splitNumber:4},
    series:[
      {type:'line',name:'用电',data:values,smooth:.28,showSymbol:false,
        lineStyle:{color:p.devWin,width:2},areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[
          {offset:0,color:p.devWin+'88'},{offset:1,color:p.live+'04'}])},
        markLine:average == null ? undefined : {silent:true,symbol:'none',lineStyle:{color:p.warn,type:'dashed'},
          label:{show:false},data:[{yAxis:average}]},
        markPoint:{symbol:'path://M10 0L13 7L21 7L15 12L17 20L10 16L3 20L5 12L0 7L7 7Z',
          symbolSize:15,symbolOffset:[0,-15],itemStyle:{color:p.warn},label:{show:false},data:recharges}},
      {type:'pictorialBar',name:'日耗',symbol:'roundRect',symbolRepeat:true,symbolSize:['55%',4],symbolMargin:1,
        itemStyle:{opacity:.65},data:values.map((v,i)=>({value:v,itemStyle:{color:colors[i]}}))},
    ],
  }));
}

// A wall unit with a vent aperture and airflow scaled by the current fan setting.
export function airUnit(ac) {
  const on = ac.power_on;
  const fan = ac.fan_speed === 102 ? .65 : clamp((ac.fan_speed ?? 45)/100);
  const color = /制冷|除湿/.test(ac.mode_name) ? 'var(--v-shadow)' : 'var(--load-ac)';
  const stream = Array.from({length:33},(_,i)=>{
    const x = 98 + i * 10;
    const dx = (i-16)*4;
    const y = 211 + fan*62 - Math.abs(dx)*.4;
    return `<path d="M${x} 133C${x} 181 ${x+dx} 179 ${x+dx*1.4} ${y}" stroke="url(#air)" stroke-width="${i%4 ? 2 : 4}" opacity="${.35+.35*Math.cos(i*.37)**2}"/>`;
  }).join('');
  return `<svg class="air-unit" viewBox="0 0 516 ${on?275:170}" role="img" aria-label="${esc(ac.device_name || '空调')} ${esc(on == null ? '状态未知' : on ? ac.mode_name : '待机')}">
    <defs>
      <linearGradient id="enamel" x2=".04" y2="1"><stop stop-color="#fbfdff"/><stop offset=".22" stop-color="#edf3fb"/><stop offset=".76" stop-color="#d1dce9"/><stop offset="1" stop-color="#b1c1d2"/></linearGradient>
      <linearGradient id="vent" x2="0" y2="1"><stop stop-color="#233344"/><stop offset="1" stop-color="#6a7e94"/></linearGradient>
      <linearGradient id="air" x2="0" y2="1"><stop stop-color="${color}"/><stop offset="1" stop-color="${color}" stop-opacity="0"/></linearGradient>
      <radialGradient id="air-glow"><stop stop-color="${color}" stop-opacity=".2"/><stop offset="1" stop-color="${color}" stop-opacity="0"/></radialGradient>
    </defs>
    <rect x="44" y="31" width="428" height="119" rx="27" fill="#000" opacity=".12"/>
    <rect x="40" y="18" width="436" height="126" rx="22" fill="#94a9c1"/>
    <rect x="40" y="13" width="436" height="116" rx="22" fill="url(#enamel)"/>
    <path d="M57 19Q258 14 459 19" fill="none" stroke="white" stroke-width="3" opacity=".72"/>
    <path d="M65 120H451L444 141H72Z" fill="url(#vent)"/>
    ${Array.from({length:24},(_,i)=>`<path d="M${84+i*15} 121l1 16" stroke="#93abba" opacity=".46"/>`).join('')}
    <rect x="66" y="117" width="384" height="${on?10:24}" rx="5" fill="url(#enamel)"/>
    <text x="74" y="58" font-family="var(--font-ui)" font-weight="600" font-size="15" fill="#627b95">Midea</text>
    <text x="433" y="77" text-anchor="end" fill="#456481" font-size="26" font-family="var(--font-mono)">${on ? n(ac.target_temp,1)+'°' : '—'}</text>
    <circle cx="423" cy="94" r="3" fill="${on?'#00a17c':'#8a9fb2'}"/>
    ${on ? `<ellipse cx="258" cy="161" rx="252" ry="100" fill="url(#air-glow)"/><g fill="none">${stream}</g>` : ''}
  </svg>`;
}
