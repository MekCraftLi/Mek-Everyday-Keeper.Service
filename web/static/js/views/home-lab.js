import { state } from '../store.js';
import { fetchAcModel, putEnergyConfig, triggerAcSample, submitAcFeedback, downloadAuthCsv } from '../api.js';
import { esc, numUnit as unit, fmtNumRaw as n, hourToHHMM, hhmmToHour } from '../util/format.js';
import { panelHTML, rawPanel } from '../ui/panel.js';
import { toast } from '../ui/toast.js';
import { renderRuleChain, wireRules } from '../viz/rulechain.js';
import { readings, clamp } from '../viz/instruments.js';
import { phaseChart, decayChart, activityClock, wireClock, tuner, wireTuner } from '../viz/thermal.js';
import { renderAcResidualChart } from '../viz/charts.js';
import { disposeAllCharts } from '../viz/echarts-theme.js';

const fields = [
  ['work_start','work_window_start_hour','工作开始'],
  ['work_end','planned_work_end_hour','收工时间'],
  ['target_eco','target_temp_eco_c','经济档 °C',16,28,.5],
  ['target_comfort','target_temp_comfort_c','舒适档 °C',16,30,.5],
  ['trigger_temp','trigger_indoor_temp_c','启动温度 °C',10,26,.5],
  ['trigger_pc_min','trigger_pc_active_minutes','在位分钟',1,180,1],
  ['max_heat_hours','max_continuous_heat_hours','制热上限 h',1,18,.5],
  ['coast_hours','coast_before_end_hours','余热滑行 h',0,6,.5],
  ['extreme_cold','extreme_cold_outdoor_temp_c','严寒阈值 °C',-30,15,.5],
  ['cooldown_min','min_off_cooldown_minutes','冷却分钟',10,480,1],
  ['lookback_days','lookback_days','回溯天数',3,180,1],
];
const paramsFrom = policy => Object.fromEntries(fields.map(([key,field])=>[key,policy[field]]));
const savePayload = params => Object.fromEntries(fields.map(([key,field])=>[field,params[key]]));
let pending;
let timer;
let failed = false;

const PRESETS = {
  eco:     { label: '工作日节能', patch: { target_eco: 19.5, target_comfort: 20.5, max_heat_hours: 6.5, coast_hours: 2.0 } },
  comfort: { label: '周末舒适',   patch: { target_eco: 20.5, target_comfort: 21.5, max_heat_hours: 8.0, coast_hours: 1.5 } },
  freeze:  { label: '极寒日',     patch: { target_eco: 20.0, target_comfort: 21.5, trigger_temp: 18.0, extreme_cold: 0.0, max_heat_hours: 8.5 } },
};

function simulator(base, params) {
  return `<aside id="simulator" aria-label="策略仿真" hidden>
    <div class="row"><h2>策略仿真</h2><button class="btn btn-xs" id="lab-close">收起</button></div>
    <div class="seg-group">${Object.entries(PRESETS).map(([k,p])=>`<button class="seg-btn" data-preset="${k}">${p.label}</button>`).join('')}</div>
    <div class="sim-fields">${fields.map(([key,,label,min,max,step])=>{
      const val = params[key];
      const attrs = min==null ? 'type="time" step="60"' : `type="number" min="${min}" max="${max}" step="${step}"`;
      return `<div class="param" data-param="${key}">
        <label for="sim-${key}">${label}</label>
        <input required id="sim-${key}" data-sim-key="${key}" ${attrs} value="${min==null ? hourToHHMM(val) : val}">
        ${min==null ? '' : `<input type="range" aria-label="${label}" min="${min}" max="${max}" step="${step}" data-drag="${key}" value="${val}">`}
        <button class="restore" data-reset="${key}" hidden>还原 ${min==null ? hourToHHMM(base[key]) : base[key]}</button>
      </div>`;
    }).join('')}</div>
    <div id="sim-state" role="status"></div>
    <div class="row"><button class="btn btn-xs" id="lab-reset-all">全部还原</button>
      <button class="btn-primary" id="lab-save-cfg" disabled>保存策略</button></div>
  </aside>`;
}

function scenarios(rows) {
  const max = Math.max(1,...rows.map(row=>row.monthly_rmb));
  return rows.map((r,i)=>{
    const valid = r.hours>=1 && r.hours<=18 && r.coast_hours<=6;
    return `<button class="scenario" data-scenario="${i}" ${valid ? '' : 'disabled'}
      title="${esc(valid ? r.note : '超出可保存策略范围，仅供比较')}">
      <span>${n(r.hours,1)}h</span>
      <span class="app-track"><i style="width:${100*r.monthly_rmb/max}%;background:var(${r.recommended?'--v-live':'--indigo'})"></i></span>
      <span>¥${n(r.monthly_rmb,1)}</span>
      <small>${r.recommended?'推荐 · ':''}${esc(r.label)} · 滑行 ${n(r.coast_hours,1)}h</small>
      <small>¥${n(r.daily_rmb,2)}/天</small></button>`;
  }).join('') || '<div class="empty-line">暂无方案</div>';
}

function inspectModel(m) {
  const {heating_ols:ols={},rc_decay:rc={},cold_start:cold={}} = m.thermal_model || {};
  const diag = m.diagnostics || {};
  const plan = m.data_collection_plan || [];
  const table = (labels,rows)=>`<div class="table-scroll"><table class="data-table">
    <thead><tr>${labels.map(l=>`<th>${esc(l)}</th>`).join('')}</tr></thead>
    <tbody>${rows.map(row=>`<tr>${row.map(v=>`<td>${esc(v??'—')}</td>`).join('')}</tr>`).join('')}</tbody>
  </table></div>`;
  const inspect = (title,body)=>panelHTML({title,body,collapsible:true,collapsed:!state.debugL3});
  const ih = m.internal_heat || null;
  const df = m.defrost || null;
  const wt = m.weather || null;
  return inspect('拟合检验',`<p class="formula">${esc(ols.equation)}</p>
    ${ols.quad_equation ? `<p class="formula muted">${esc(ols.quad_equation)} · R² ${n(ols.quad_r_squared,3)} · RMSE ${n(ols.quad_rmse_w,1)} W</p>` : ''}
    ${readings([['样本',n(ols.sample_count)],['MAE',unit(ols.mae_w,'W',1)],['边际费用',unit(ols.marginal_rmb_per_c_hour,'元/°C·h',3)],['变频底噪',unit(ols.min_inverter_floor_w,'W')]])}
    ${ih ? readings([['全屋均值',unit(ih.avg_total_meter_w,'W')],['空调均值',unit(ih.avg_ac_power_w,'W')],['内热中位',unit(ih.median_internal_w,'W'),'v-shadow'],['内热 P90',unit(ih.p90_internal_w,'W')]]) : ''}
    ${df ? readings([['化霜识别',unit(df.event_count,'次')],['化霜均时',unit(df.avg_duration_min,'分',1)],['回升峰值',unit(df.avg_peak_rebound_w,'W')],['气象校准',wt?.ac_sensor_vs_nmc_bias_c!=null?unit(wt.ac_sensor_vs_nmc_bias_c,'°C',2,{signed:true}):'待累计']]) : ''}
    ${table(['ΔT 中心','样本','均值 W','中位 W','预测 W','残差 W'],(ols.dt_buckets || []).map(b=>
      [b.dt_center,b.count,b.mean_power_w,b.median_power_w,b.predicted_w,b.residual_w]))}`) +
    inspect('冷启与滑行',`${readings([['冷启 30m',unit(cold.avg_power_30m_w,'W')],['稳态',unit(cold.avg_steady_w,'W')],['重启开销',unit(cold.avg_overhead_kwh,'kWh',2)],['费用',unit(cold.avg_overhead_rmb,'元',2)],['15m 温升',unit(cold.avg_15m_temp_rise_c,'°C',1)]])}
    ${table(['关机时间','运行 h','15m 尖峰','2h 温降','3h 温降'],(rc.coast_episodes||[]).map(r=>[r.off_at,r.heat_run_h,r.spike_15m_c,r.drop_120m_c,r.drop_180m_c]))}
    ${table(['冷却开始','时长 h','起始 °C','结束 °C','τ h'],(rc.segments||[]).map(r=>[r.start_at,r.duration_h,r.tin_start,r.tin_end,r.tau_h]))}
    ${table(['冷启时间','时长 h','目标 °C','升温 °C','额外 kWh'],(cold.episodes||[]).map(r=>[r.start_at,r.duration_h,r.target_temp,r.rise_15m_c,r.overhead_kwh]))}`) +
    inspect('模型可信度',`<p>${esc(diag.confidence_level)} · ${n(diag.confidence_score)} / 100</p>
      <p>待校准　${esc(diag.next_calibration_target)}</p>
      <p>缺失　${esc((diag.missing_raw_sensors || []).join('、') || '无')}</p>
      <ul>${(diag.known_biases || []).map(b=>`<li>${esc(b)}</li>`).join('')}</ul>
      ${table(['设定 °C','样本','室外 °C','平均 W'],(diag.target_temp_coverage || []).map(c=>[c.target_temp_c,c.samples,c.avg_tout,c.avg_power_w]))}`) +
    inspect('采集计划',plan.map(p=>`<article class="plan"><h3>${esc(p.priority)}　${esc(p.title)}</h3>
      <p>${esc(p.current_status)}</p><p>${esc(p.why_needed)}</p><p>${esc(p.how_to_collect)}</p><p>${esc(p.model_upgrade)}</p></article>`).join('')) +
    rawPanel('完整模型',m);
}

function renderReport(host, m, change) {
  const live = m.live_state || {};
  const dec = m.decision || {};
  const base = state.acModelBaseline?.decision || {};
  const {heating_ols:ols={},rc_decay:rc={}} = m.thermal_model || {};
  const matrix = m.setpoint_matrix || [];
  const rows = m.runtime_scenarios || [];
  const activity = m.activity_profile || {};
  const heating = live.predicted_steady_w != null;
  const residual = live.power_residual_w;
  const planned = dec.recommended_window_label;
  const charge = live.thermal_charge_pct;
  const phase = panelHTML({
    title:'温差与功率',iconName:'now',span:7,cls:'phase-stage',
    actions:`<span>${ols.ready ? 'OLS' : '参考模型'}　R² ${ols.ready ? n(ols.r_squared,3) : '—'}</span>`,
    body:`${readings([['温差',unit(live.delta_t,'°C',1)],['实测',unit(live.actual_power_w,'W'),'load-ac'],
      ['预测',unit(live.predicted_steady_w,'W'),'v-shadow'],['残差',unit(residual,'W',0,{signed:true})]])}
      <div id="phase" role="img" aria-label="制热功率回归，散点为分桶实测均值，包络为正负一倍均方根误差"></div>
      <div class="row chart-key"><span class="st-live">● 分桶均值</span><span class="voice-shadow-txt">拟合 ± ${n(ols.rmse_w)} W</span>
      <span style="color:var(--load-ac)">${!heating ? '非稳态制热' : residual == null ? '缺少功率' : residual===0 ? '符合预测' : residual>0?'↑ 高于预测':'↓ 低于预测'}</span></div>`,
  });
  const decision = panelHTML({
    title:'控温建议',span:5,iconName:'air',cls:'verdict',
    badge:`<span class="badge badge-shadow">${dec.mode === 'active_control' ? '主动模式' : '影子推演'}</span>`,
    actions:'<button id="lab-edit" class="btn-primary btn-xs">调整策略</button>',
    body:`<div class="verdict-main">
        ${base.action_label && base.action_label!==dec.action_label ? `<s>${esc(base.action_label)}</s>` : ''}
        <strong>${esc(dec.action_label || '待计算')}</strong>
        <div class="muted">${base.recommended_window_label && planned!==base.recommended_window_label ? `<s>${esc(base.recommended_window_label)}</s> → ` : ''}
          ${esc(planned)}　${unit(dec.recommended_daily_hours,'h',1)}</div>
      </div>
      ${renderRuleChain(dec)}
      <details class="why"><summary>判定依据</summary><p>${esc(dec.reason_summary)}</p>
        <p>截止 ${esc(dec.coast_cutoff_label)}　目标 ${n(dec.recommended_target_temp,1)} °C</p></details>
      ${readings([['连续制热',unit(live.current_run_hours,'h',1)],['本轮用电',unit(live.current_run_kwh,'kWh',1)],['可信度',unit(m.diagnostics?.confidence_score,'/100')]])}
      <div class="fb-chips" role="group" aria-label="体感与环境标记">
        <span class="muted">体感标记</span>
        <button type="button" class="chip" data-fb-kind="cold">偏冷</button>
        <button type="button" class="chip" data-fb-kind="comfort">刚好</button>
        <button type="button" class="chip" data-fb-kind="warm">偏热</button>
        <button type="button" class="chip ${live.active_ventilation?'is-active':''}" data-fb-kind="vent">开窗通风</button>
      </div>`,
  });
  const temperature = panelHTML({title:'温度与费用',iconName:'tune',span:7,cls:'tuner',body:tuner(matrix)});
  const schedule = panelHTML({title:'运行方案',span:5,iconName:'clock',actions:'月费',body:scenarios(rows)});
  const clock = panelHTML({title:'作息与气候',iconName:'moon',span:5,body:activityClock(activity,m.policy || {})});
  const decay = panelHTML({title:'余热滑行',iconName:'air',span:7,
    actions:`<span>τ ${rc.ready ? n(rc.tau_median_hours,1)+'h' : '—'}</span>`,
    body:`<div class="row"><span>墙体蓄热　${n(charge)}%</span><span class="st-warn">${live.sensor_post_off_spike?'传感器虚高':'前 15 分钟 · 盘管余热'}</span></div>
    <div class="charge"><i style="width:${clamp((charge??0)/100)*100}%"></i></div>
    <div id="decay"></div><div class="row chart-key"><span style="color:var(--load-ac)">蓄热后</span>
      <span class="voice-shadow-txt">短时制热</span><span>ΔT · 关机后</span></div>`});
  const wt = m.weather || null;
  const ih = m.internal_heat || null;
  const physical = panelHTML({ title:'运行环境',collapsible:true,body:`
    ${readings([['室内',unit(live.indoor_temp,'°C',1)],['室外',unit(live.outdoor_temp,'°C',1)],
      ['在位',unit(live.pc_continuous_min,'分钟',1)],['今日活跃',unit(live.pc_today_active_hours,'h',1)]])}
    <div class="kv-list">
      <div><span>运行状态</span><span>${esc(live.operating_regime_label || '—')}</span></div>
      <div><span>室外温来源</span><span>${esc(live.outdoor_source || '—')}</span></div>
      <div><span>气象站</span><span>${esc(wt?.station_name || '西安长安')} · 湿度 ${wt?.humidity_pct!=null?n(wt.humidity_pct,0)+'%':'—'} · 风速 ${wt?.wind_speed_ms!=null?n(wt.wind_speed_ms,1)+'m/s':'—'}</span></div>
      <div><span>明夜预报</span><span>${wt?.forecast_next_min_c!=null?`${n(wt.forecast_next_min_c,0)}~${n(wt.forecast_next_max_c,0)}°C ${esc(wt.forecast_next_info||'')}`:'待采集'}</span></div>
      <div><span>非空调内热</span><span>${ih ? `中位数 ${n(ih.median_internal_w)}W (${ih.paired_intervals} 区间)` : '待累计'}</span></div>
      <div><span>电脑</span><span>${live.pc_active_now ? '活跃' : '未活跃'} · ${esc(live.pc_last_process || '—')}</span></div>
    </div>${live.sensor_spike_note ? `<p class="st-warn">${esc(live.sensor_spike_note)}</p>` : ''}`});
  const history = panelHTML({title:'功率残差',iconName:'now',
    actions:`<button class="btn btn-xs" id="lab-sample">立即采样</button><button class="btn btn-xs" id="lab-export">导出 CSV</button><button class="btn btn-xs" id="lab-copy-json">复制 JSON</button>`,
    body:'<div id="lab-residual-chart" style="height:220px"></div>'});
  disposeAllCharts();
  host.innerHTML = phase+decision+temperature+schedule+decay+clock+history+physical+inspectModel(m);
  phaseChart(ols,live);
  decayChart(rc);
  wireRules(host,dec);
  wireClock(host,activity);
  wireTuner(host,matrix,target=>change({target_eco:target}));
  host.querySelectorAll('[data-scenario]').forEach(btn=>btn.onclick=()=>{
    const row = rows[+btn.dataset.scenario];
    change({max_heat_hours:row.hours,coast_hours:row.coast_hours});
  });
  const samples = (state.acDetail?.ac_samples || []).filter(s=>s.power_on && (s.mode===4 || s.mode_name==='制热') && s.realtime_power_w!=null);
  if (!renderAcResidualChart('lab-residual-chart',samples,ols)) {
    host.querySelector('#lab-residual-chart').innerHTML='<div class="empty-line">暂无制热样本</div>';
  }
}

export function renderHomeLabView(root,ctx) {
  const m = state.acModel;
  if (!m?.policy) {
    root.innerHTML = '<div class="stage empty-line">暂无热力学数据</div>';
    return;
  }
  const base = paramsFrom(state.acModelBaseline?.policy || m.policy);
  const params = state.acSimParams || {...base};
  root.innerHTML = `<div class="studio">${simulator(base,params)}<div id="report" class="grid-12"></div></div>`;
  const form = root.querySelector('#simulator');
  const report = root.querySelector('#report');
  const status = form.querySelector('#sim-state');
  const save = form.querySelector('#lab-save-cfg');
  const visible = show => {
    state.simOpen = show;
    form.hidden = !show;
    report.querySelector('#lab-edit')?.setAttribute('aria-expanded',String(show));
    root.querySelector('.studio').classList.toggle('editing',show);
    if (show) form.setAttribute('data-editing','');
    else form.removeAttribute('data-editing');
  };
  function reflect() {
    let diffs = 0;
    for (const [key,,,min] of fields) {
      const val = params[key];
      const dirty = Math.abs(val-base[key]) > .0001;
      if (dirty) diffs++;
      const row = form.querySelector(`[data-param="${key}"]`);
      row.classList.toggle('dirty',dirty);
      row.querySelector('.restore').hidden = !dirty;
      const input = row.querySelector('[data-sim-key]');
      if (document.activeElement!==input) input.value = min==null ? hourToHHMM(val) : val;
      const drag = row.querySelector('[data-drag]');
      if (drag) drag.value = val;
    }
    status.textContent = failed ? '推演失败，请重新调整' : state.simBusy ? '推演中…' :
      diffs ? `${diffs} 项未保存 · ${state.acSimLatencyMs} ms` : '已与服务端同步';
    report.querySelector('#lab-edit').textContent = diffs ? '调整策略 · '+diffs : '调整策略';
    save.disabled = !diffs || state.simBusy || failed || !!form.querySelector(':invalid');
  }
  function paint(model) {
    renderReport(report,model,change);
    const toggle = report.querySelector('#lab-edit');
    toggle.setAttribute('aria-controls','simulator');
    toggle.setAttribute('aria-expanded',String(!form.hidden));
    toggle.onclick = ()=>{
      visible(form.hidden);
      if (!form.hidden) form.querySelector('#lab-close').focus({preventScroll:true});
    };
    report.querySelector('#lab-copy-json').onclick = async ()=>{
      try {
        await navigator.clipboard.writeText(JSON.stringify(model,null,2));
        toast('模型数据已复制','pass');
      } catch { toast('无法访问剪贴板，请展开完整模型','warn'); }
    };
    report.querySelector('#lab-sample').onclick = async ()=>{
      try { await triggerAcSample(); await ctx.reloadAcModel(); }
      catch (e) { toast(e.message,'crit'); }
    };
    report.querySelector('#lab-export').onclick = async ()=>{
      try { await downloadAuthCsv('/api/v1/energy/ac/export.csv','ac-training.csv'); }
      catch (e) { toast(e.message,'crit'); }
    };
    report.querySelectorAll('[data-fb-kind]').forEach(btn=>{
      btn.onclick = async ()=>{
        try {
          await submitAcFeedback({ kind: btn.dataset.fbKind });
          toast('已记录：'+btn.textContent.trim(),'pass');
          await ctx.reloadAcModel();
        } catch (e) { toast(e.message,'crit'); }
      };
    });
    if (state.debugL3) report.querySelectorAll('.l3-collapsible').forEach(el=>el.open=true);
  }
  function change(patch) {
    visible(true);
    Object.assign(params,patch);
    params.target_comfort = Math.max(params.target_eco,params.target_comfort);
    state.acSimParams = fields.some(([key])=>Math.abs(params[key]-base[key])>.0001) ? params : null;
    const revision = ++state.simRevision;
    clearTimeout(timer);
    pending?.abort();
    failed = false;
    state.simBusy = true;
    reflect();
    timer = setTimeout(async ()=>{
      pending = new AbortController();
      const t = performance.now();
      try {
        const result = await fetchAcModel(params,pending.signal);
        if (state.simRevision !== revision) return;
        state.acSimLatencyMs = Math.round(performance.now()-t);
        state.simBusy=false;
        if (state.route==='home' && state.subRoute==='lab') {
          state.acModel = result;
          if (report.isConnected) paint(result);
          else renderHomeLabView(root,ctx);
        }
      } catch(e) {
        if (state.simRevision === revision && e.name!=='AbortError') {
          failed = true;
          toast(e.message,'crit');
        }
      } finally {
        if (state.simRevision===revision) {
          state.simBusy=false;
          if (report.isConnected) reflect();
          else if (failed && state.route==='home' && state.subRoute==='lab') renderHomeLabView(root,ctx);
        }
      }
    },300);
  }
  form.oninput = e=>{
    const el = e.target;
    const key = el.dataset.simKey || el.dataset.drag;
    if (!key) return;
    if (!el.validity.valid) {
      save.disabled = true;
      status.textContent = '请检查输入范围';
      return;
    }
    const value = el.type==='time' ? hhmmToHour(el.value) : +el.value;
    if (key==='target_comfort' && value<params.target_eco) el.value=params.target_eco;
    change({[key]:value});
  };
  form.querySelectorAll('[data-reset]').forEach(btn=>btn.onclick=()=>change({[btn.dataset.reset]:base[btn.dataset.reset]}));
  form.querySelectorAll('[data-preset]').forEach(btn=>btn.onclick=()=>change(PRESETS[btn.dataset.preset].patch));
  form.querySelector('#lab-reset-all').onclick = ()=>change(base);
  form.querySelector('#lab-close').onclick = ()=>{
    visible(false);
    report.querySelector('#lab-edit').focus({preventScroll:true});
  };
  save.onclick = async ()=>{
    if (save.disabled) return;
    form.inert=true;
    save.disabled=true;
    try {
      const result = await putEnergyConfig({thermostat:savePayload(params)});
      const saved = result.config?.thermostat || savePayload(params);
      state.acModelBaseline = {...state.acModel,policy:saved};
      state.acSimParams=null;
      state.simOpen=false;
      toast('策略已保存','pass');
      if (report.isConnected) await ctx.reloadAcModel();
    } catch(e) {
      toast(e.message,'crit');
    } finally {
      form.inert=false;
      if (report.isConnected) reflect();
    }
  };
  paint(m);
  visible(state.simOpen);
  reflect();
}
