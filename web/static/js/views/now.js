import { state, resolveApp } from '../store.js';
import { computeSleep24h, resolveTimeRange } from '../util/time.js';
import { esc, numUnit as unit, fmtNumRaw as n, fmtDurShort as duration, fmtClock, renderStatusBadge } from '../util/format.js';
import { panelHTML, icon } from '../ui/panel.js';
import { dayDial, fuelGauge, readings, reserve } from '../viz/instruments.js';
import { activityBins } from '../viz/spine.js';
import { mountChart, palette, baseChartOption, axisStyle } from '../viz/echarts-theme.js';
import { openDeviceInspector, openAppInspector, openMomentSlice } from '../ui/drawer.js';

function trend(range) {
  const p = palette();
  const bins = 96;
  const step = (range.to-range.from)/bins;
  const data = activityBins(state.blocks, range.from, range.to, bins);
  const names = ['桌面','手机'];
  const colors = [p.devWin,p.devPhone];
  const block = i => range.from + step*i;
  const chart = mountChart('activity-wave',baseChartOption({
    grid:{top:15,bottom:30,left:42,right:16},
    tooltip:{...baseChartOption().tooltip,formatter:points=>{
      const i = points[0].dataIndex;
      const day = new Date(block(i)).toLocaleDateString('zh-CN',{month:'numeric',day:'numeric'});
      return `${day}  ${fmtClock(block(i))} – ${fmtClock(block(i+1))}<br>` +
        points.map(pt=>`${pt.marker} ${pt.seriesName}　${duration(data[pt.seriesIndex][i])}`).join('<br>');
    }},
    xAxis:{type:'category',boundaryGap:false,data:Array.from({length:bins},(_,i)=>block(i)),
      ...axisStyle(),axisLabel:{color:p.fg3,hideOverlap:true,interval:innerWidth<630?23:11,
        formatter:t=>step*bins>86400000 ? new Date(+t).toLocaleDateString('zh-CN',{month:'numeric',day:'numeric'}):fmtClock(+t)}},
    yAxis:{type:'value',min:0,max:100,interval:25,...axisStyle(),axisLabel:{formatter:'{value}%',color:p.fg3,fontSize:11}},
    series:names.map((name,i)=>({
      name,type:'line',smooth:.22,smoothMonotone:'x',showSymbol:false,
      data:Array.from(data[i],v=>step>0 ? +(v/step*100).toFixed(2) : 0),
      itemStyle:{color:colors[i]},lineStyle:{width:2.2,color:colors[i]},
      areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[
        {offset:0,color:colors[i]+'98'},{offset:1,color:colors[i]+'06'}])},
    })),
  }));
  chart?.getZr().on('click',e=>{
    const pt = [e.offsetX,e.offsetY];
    if (chart.containPixel('grid',pt)) openMomentSlice(Math.round(block(chart.convertFromPixel({xAxisIndex:0},pt[0])+.5)));
  });
}

function airWave(samples) {
  const p = palette();
  const list = samples.filter(s=>s.ok && s.indoor_temp != null);
  if (!list.length) {
    document.getElementById('air-wave').innerHTML = '<div class="empty-line">暂无室温采样</div>';
    return;
  }
  mountChart('air-wave',baseChartOption({
    grid:{top:12,bottom:14,left:2,right:2},
    xAxis:{type:'time',show:false},yAxis:{type:'value',show:false,scale:true},
    series:[['室内',p.loadAc,'indoor_temp'],['室外',p.devWin,'outdoor_temp']].map(([name,color,key])=>({
      name,type:'line',symbol:'none',smooth:.2,itemStyle:{color},
      lineStyle:{width:2},areaStyle:{color:new echarts.graphic.LinearGradient(0,0,0,1,[
        {offset:0,color:color+'66'},{offset:1,color:color+'00'}])},data:list.map(s=>[s.ts*1000,s[key]]),
    })),
  }));
}

export function renderNowView(root,ctx) {
  const range = resolveTimeRange(state.timePreset,state.dateISO);
  const f = state.insights?.focus || {};
  const meter = state.energyOverview?.stats || state.ambientEnergy?.meter || {};
  const ac = state.acDetail?.ac_stats || state.energyOverview?.ac_stats || state.ambientEnergy?.ac || {};
  const dec = state.acModelBaseline?.decision;
  const action = {
    TURN_ON_HEAT:'开启制热', KEEP_HEATING:'保持制热', LOWER_SETPOINT:'下调温度',
    COAST_TURN_OFF:'余热滑行', STAY_OFF:'维持关机', HOLD_MANUAL:'手动模式',
  }[dec?.action] || dec?.action_label;
  const {days,until,margin} = reserve(meter);
  const sleep = computeSleep24h(state.sessions24h);
  const devices = state.devices.filter(d=>!state.deviceId || state.deviceId === d.id);
  const interactiveDevs = devices.filter(d => d.os !== 'openwrt' && d.os !== 'freertos-bk7252nl');
  const dev = interactiveDevs.find(d=>['active','meeting'].includes(d.activity_state)) || interactiveDevs[0] || devices[0];
  const devIcon = os => os === 'android' ? 'phone' : os === 'openwrt' ? 'router' : os === 'freertos-bk7252nl' ? 'camera' : 'machines';
  const app = dev?.last_process && resolveApp(dev.last_process,dev.id);
  const apps = (state.insights?.top_apps || []).slice(0,5);
  const links = state.netOverview?.links || [];
  const wave = panelHTML({
    span:8, title:'活动节律', iconName:'now',cls:'activity-stage',
    actions:`<div class="key"><i></i>桌面<i></i>手机</div><a href="#/days" aria-label="查看时间轨">${icon('right')}</a>`,
    body:`${readings([['活跃时长',duration(f.total_active_ms)],['深度专注',duration(f.deep_focus_ms),'v-live'],['专注占比',unit(f.deep_focus_pct,'%',1)],['手机拿起',unit(state.pickupsTotal,'次')]])}
      <div id="activity-wave" class="chart-box" role="img" aria-label="${esc(range.label)}各时段桌面与手机活跃占比"></div>
      <button class="live-app" id="now-active" ${dev ? '' : 'disabled'}>
        ${app?.iconUrl ? `<img width="26" height="26" src="${esc(app.iconUrl)}" alt="">` : icon(dev?.os === 'android' ? 'phone':'machines')}
        <strong class="ellipsis">${esc(app?.label || dev?.name || '暂无设备')}</strong>
        ${renderStatusBadge(dev?.activity_state)}
        <span class="muted ellipsis">${esc(dev?.last_title || dev?.activity_summary || '')}</span>
        <span class="spacer"></span><span class="muted">${esc(dev?.name)}</span>
      </button>`,
  });
  const rest = panelHTML({span:4,title:'睡眠',cls:'sleep-stage',iconName:'moon',
    actions:`<button id="now-add-sleep">${icon('plus')} 补录</button>`,
    body:`${dayDial(sleep)}<div class="rest-log">${sleep.segments.length ? sleep.segments.map(s=>
      `<button data-sleep="${s.start}" class="num">${fmtClock(s.start)} – ${fmtClock(s.end)}</button>`).join('') : '暂无睡眠记录'}</div>`,
  });
  const energy = panelHTML({span:4,title:'电量续航',iconName:'bolt',cls:'reserve',
    actions:`<a href="#/home/energy">电表 ${icon('right')}</a>`,
    body:`<div class="mini-fuel">${fuelGauge(meter)}
      <div><span class="muted">到红线</span><strong class="readout ${margin != null && margin <= 0 ? 'st-crit':''}">${unit(days,'天',1)}</strong>
      <span class="muted">${until}</span></div></div>
      ${readings([['余额',unit(meter.current_balance,'元',2)],['24h 用电',unit(meter.consumed_24h_power,'kWh',1)]])}`,
  });
  const room = panelHTML({span:4,title:'室内气候',cls:'climate',iconName:'air',
    actions:`<a href="#/home/ac">${esc(ac.power_on == null ? '空调' : ac.power_on ? ac.mode_name : '已关机')} ${icon('right')}</a>`,
    body:`${readings([['室内',unit(ac.indoor_temp,'°C',1),'load-ac'],['室外',unit(ac.outdoor_temp,'°C',1),'v-shadow'],['功率',unit(ac.realtime_power_w,'W')]])}
      <div id="air-wave" role="img" aria-label="近 24 小时室内外温度"></div>
      <a class="advice" href="#/home/lab"><span>${dec?.mode === 'active_control' ? '控温建议':'影子建议'}</span><b>${esc(action || '暂无建议')}</b>${dec?.recommended_target_temp != null ? unit(dec.recommended_target_temp,'°C',1):''}${icon('right')}</a>`,
  });
  const ranking = panelHTML({span:4,title:'常用应用',iconName:'memory',cls:'ranking',
    actions:`<a href="#/days">全部 ${icon('right')}</a>`,
    body:apps.map((a,i)=>`<button class="app-rank" data-app="${i}">
      ${a.icon_data_url ? `<img alt="" width="22" height="22" src="${esc(a.icon_data_url)}">` : icon('machines')}
      <span class="ellipsis">${esc(a.app_label || a.process_name)}</span>
      <span class="app-track"><i style="width:${a.duration_ms/Math.max(1,apps[0].duration_ms)*100}%;background:var(--series-${i+1})"></i></span>
      <span class="num">${duration(a.duration_ms)}</span></button>`).join('') || '<div class="empty-line">暂无应用记录</div>',
  });
  root.innerHTML = `<div class="grid-12">${wave}${rest}${energy}${room}${ranking}</div>
    <div class="connections">${devices.map((d,i)=>`<button data-device="${i}">${icon(devIcon(d.os))} ${esc(d.name)} ${renderStatusBadge(d.activity_state)}</button>`).join('')}
    <a href="#/machines/net">${icon('signal')} Mek-Net　${links.filter(l=>l.live?.up).length} / ${links.length}</a></div>`;
  trend(range);
  airWave(state.spineSamples);
  root.querySelector('#now-active').onclick = ()=>openDeviceInspector(dev);
  root.querySelector('#now-add-sleep').onclick = ()=>ctx.openBackfill(Date.now()-7*3600000,Date.now(),{title:'睡觉',tags:['life','sleep']});
  root.querySelectorAll('[data-sleep]').forEach(el=>el.onclick=()=>openMomentSlice(+el.dataset.sleep,true));
  root.querySelectorAll('[data-app]').forEach(el=>el.onclick=()=>{
    const a = apps[el.dataset.app];
    openAppInspector(a.process_name,a.device_id);
  });
  root.querySelectorAll('[data-device]').forEach(el=>el.onclick=()=>openDeviceInspector(devices[el.dataset.device]));
}
