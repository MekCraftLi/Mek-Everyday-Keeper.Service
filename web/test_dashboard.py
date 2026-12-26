"""Offline browser regression checks. Run with Python 3 and Playwright Chromium."""
import math
import mimetypes
import os
from datetime import datetime, timedelta
from pathlib import Path

from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

STATIC = Path(__file__).resolve().parent / 'static'
NOW = int(datetime.now().timestamp() * 1000)
HOUR = 3600000


def fixtures():
    devices = [
        dict(name="Mek-Host", os="windows", id="win-main", collecting=True, activity_state="active",
             cpu_pct=28, last_process="Code.exe", last_title="main.go — Everyday Keeper", last_metric_at=NOW),
        dict(name="Android", os="android", id="android-rmx3700", collecting=True, activity_state="idle",
             last_process="Chrome", last_metric_at=NOW),
        dict(name="OpenWrt8", os="openwrt", id="router-openwrt8", collecting=True, activity_state="active",
             cpu_pct=4.5, mem_pct=34.2, temp_c=55.8, load1=0.05, disk_pct=5.0,
             last_process="OpenWrt · IPIP 网关", activity_summary="负载 0.05 · 内存 34% · 55.8°C", last_metric_at=NOW),
        dict(name="MR3000D", os="openwrt", id="router-mr3000d", collecting=True, activity_state="active",
             cpu_pct=18.2, mem_pct=46.1, temp_c=48.5, load1=1.42, disk_pct=10.0,
             last_process="OpenWrt · IPIP 网关", activity_summary="负载 1.42 · 内存 46% · 48.5°C", last_metric_at=NOW),
    ]
    apps = ["Visual Studio Code", "Firefox", "Terminal", "Obsidian", "音乐"]
    top = [dict(process_name="Code.exe" if i == 0 else app, app_label=app, device_id=devices[0]['id'],
                duration_ms=int(HOUR*3/(1+i)), share_pct=40/(i+1), category_label="工作") for i, app in enumerate(apps)]
    blocks, ac, samples, hourly, profile = [], [], [], [], []
    for i in range(288):
        t = NOW - (288-i)*300000
        on = i < 96 or i >= 233
        for j, device in enumerate(devices):
            if 101 < i < 181 or (i+j) % (8 if j else 13) == 0:
                continue
            length = int(300000 * (.49+.33*math.sin(i*.2+j)+.17*math.cos(i*.52+j)) / (1+2*j))
            blocks.append(dict(start_at=t, end_at=t+length, duration_ms=length, device_id=device['id'],
                               process_name=device['last_process'], sample_title="日常记录"))
        ts = int(t/1000)
        stamp = datetime.fromtimestamp(ts).isoformat()
        ac.append(dict(ts=ts, sampled_at=stamp, ok=1, power_on=int(on), mode=4, mode_name="制热", target_temp=21,
                       indoor_temp=round(20+2*math.sin(i/27),1), outdoor_temp=round(4+5*math.cos(i/45),1),
                       realtime_power_w=round(585+140*math.sin(i*.35)) if on else 0))
        if i % 6 == 0:
            samples.append(dict(ts=ts, sampled_at=stamp, ok=1, balance=61-i/30, power=78-i/20,
                                power_consumed=.2, power_rate_per_hour=round(.62+.25*math.sin(i/23),2)))
    for h in range(24):
        hourly.append(dict(hour=h,desktop_ms=HOUR*(.5+.36*math.cos(h/3)),mobile_ms=HOUR*.1,switches=h*3))
        profile.append(dict(hour=h,pc_active_min_day=25+20*math.cos(h/3),ac_on_pct=42+40*math.cos(h/4),
                            avg_outdoor_temp_c=round(7-5*math.cos(h/4),1)))
    days = [dict(date=(datetime.now()-timedelta(days=29-i)).date().isoformat(),power_consumed=12+6*math.sin(i*.62)+i%4,
                 recharge_power=60 if i in (6,19) else 0,desktop_ms=7*HOUR,mobile_ms=HOUR,switches=90) for i in range(30)]
    stats = dict(current_balance=50.64,current_power=63.3,estimated_days_left=4.9,avg_daily_power=12.91,
                 avg_30d_daily_power=12.33,consumed_24h_power=13.2,consumed_24h_balance=10.56,
                 latest_power_rate=.84,latest_balance_rate=.67,peak_24h_power_rate=1.24,
                 last_attempt_ok=True,meter_meta=dict(price=.8,cut_threshold_kwh=10,online_state=1))
    climate = dict(ac[-1],fan_speed=102,mode_name='制热',avg_24h_power_w=452,
                   peak_24h_power_w=1400,consumed_24h_kwh=7.6,device_name='美的空调')
    policy = dict(work_window_start_hour=19, planned_work_end_hour=5,target_temp_eco_c=19.5,
                  target_temp_comfort_c=21,trigger_indoor_temp_c=17, trigger_pc_active_minutes=15,
                  max_continuous_heat_hours=7,coast_before_end_hours=2,extreme_cold_outdoor_temp_c=-1,
                  min_off_cooldown_minutes=90,lookback_days=30)
    buckets = [dict(dt_center=i,avg_dt=i,mean_power_w=round(i*60-430+50*math.cos(i)),median_power_w=i*60-450,
                    predicted_w=i*60-430,count=120+i) for i in range(12,27,2)]
    model = dict(policy=policy,live_state=dict(climate,delta_t=17,thermal_charge_pct=68,actual_power_w=660,
                 predicted_steady_w=590,power_residual_w=70,current_run_hours=3.3,current_run_kwh=2.2),
                 decision=dict(action_label='保持制热',recommended_daily_hours=7,recommended_window_label='19:00 – 02:00',
                 recommended_target_temp=20,coast_cutoff_label="02:00",reason_summary='处于工作时段，室内温度稳定。',
                 rule_trace=[dict(id=f'R{i}',name='工作时段',actual='19:30',threshold='19:00',detail='测试说明',
                                  status='pass' if i!=5 else 'warn') for i in range(1,8)]),
                 thermal_model=dict(heating_ols=dict(ready=True,low_load_threshold_dt=10,intercept_w=-430,slope_w_per_c=60,r_squared=.862,
                 rmse_w=90,mae_w=51,sample_count=2800,dt_buckets=buckets,equation="P = −430 + 60·ΔT"),
                 rc_decay=dict(ready=True,tau_median_hours=9.2,short_heat_drop_2h_c=4.1,long_heat_drop_2h_c=2.2,
                               long_heat_drop_3h_c=3.3,avg_post_off_spike_15m_c=5.8)),
                 activity_profile=dict(hourly=profile,median_daily_work_hours=7.1),diagnostics=dict(confidence_score=83),
                 setpoint_matrix=[dict(target_temp_c=18.5+i*.5,delta_t=14+i*.5,predicted_steady_w=430+i*30,
                 rmb_per_hour=.32+i*.03,daily_rmb_optimal=2+i*.2,monthly_rmb_optimal=60+6*i,
                 delta_vs_eco_month_rmb=6*(i-2),recommended=i==2) for i in range(10)],
                 runtime_scenarios=[dict(hours=i,coast_hours=2,label=f'{i} 小时',daily_rmb=i*.39,monthly_rmb=i*11.7,
                                         recommended=i==7) for i in [5.5,7,8,10,24]])
    links = [dict(id=str(i),short_name=f'Link {i}',name=f'Link {i}',protocol='TCP', mtu=1420, station_ip='192.0.2.1', peer_ip='192.0.2.2', live=dict(up=1, icmp_rtt_ms=12+i*6,
             icmp_p95_ms=30,loss_pct=0,rx_bps=2300000), points=[dict(ts=s['ts'],icmp_rtt_ms=s['power']+i*5) for s in samples])
             for i in range(4)]
    assets = [dict(id=f'sample-{i}',kind='screenshot',device_id=devices[0]['id'],
                   captured_at=NOW-i*HOUR,mime_type='image/svg+xml',width=720,height=480,
                   annotations=[dict(kind='note',content='笔记')] if i else []) for i in range(3)]
    attributes = dict(power=True, eco_mode=False, dry=None, boost_mode=True, fresh_air_power=False,
                      **{f'attribute_{i}': i for i in range(53)})
    return {
        'query/assets':dict(assets=assets),
        'query/entities':dict(entities=[dict(device_id=devices[0]['id'],external_key="code.exe",
                                             data_json=dict(app_label="VS Code"))]),
        'status':dict(version='test',uptime_sec=900,counts=dict(devices=2)),
        'devices':dict(devices=devices),
        'sessions':dict(sessions=[dict(id='sleep',title='睡眠',start_at=NOW-15*HOUR,end_at=NOW-8*HOUR,tags=['sleep'])]),
        'query/insights':dict(pickups_total=27,insights=dict(focus=dict(total_active_ms=7*HOUR+720000,
            deep_focus_ms=4*HOUR+1380000,deep_focus_pct=60.9,desktop_active_ms=6*HOUR,mobile_active_ms=HOUR),
            top_apps=top,hourly=hourly,daily_trend=days[-7:],categories=[dict(key='a',label='工作',share_pct=63,duration_ms=4*HOUR)])),
        'query/timeline':dict(blocks=blocks),
        'query/metrics':dict(buckets=[dict(bucket_ts=s['ts']*1000,avg=s['power'],min=s['power']-3,max=s['power']+3,count=5) for s in samples]),
        'energy/overview':dict(stats=stats, ac_stats=climate, daily=days, samples=samples,
                               recent_samples=samples[-40:], ac_samples=ac,
                               config=dict(sampling=dict(ac_interval_seconds=30, interval_minutes=30),
                                           alerts=dict(enabled=True, low_balance_threshold=None))),
        'energy/ac/detail':dict(ac_stats=climate,ac_samples=ac,latest_raw_attributes=attributes,range='24h'),
        'energy/ac/model':model,
        'net/links/overview':dict(available=True,active_default_link='0',links=links,audit=[
            dict(status='pass', title=f'连接检查 {i}', detail=f'检查详情 {i}') for i in range(8)]),
        'net/links/benchmarks':dict(runs=[
            dict(ts=NOW//1000, link_id='test-link', ok=True, duration_sec=5, tx_mbps=52.4, rx_mbps=46.21,
                 retransmits=1, rtt_ms=3.1, jitter_ms=0.27)]),
        'net/links/series':dict(links=links),
        'routers/overview':dict(enabled=True, poll_interval_seconds=30, routers=[
            dict(id='router-openwrt8', name='OpenWrt8', role='station', ip='192.168.0.1', arch='aarch64 · 4C',
                 wan_iface='eth2', lan_iface='br-lan', tunnel_iface='f2p-lan', disk_mount='/overlay',
                 online=True, last_poll_at=NOW, cpu_pct=4.5, mem_pct=34.2, mem_used_mb=165.8, mem_total_mb=485.0,
                 load1=0.05, temp_c=55.8, disk_pct=5.0, uptime_sec=65482, conntrack=222,
                 wan_rx_bps=1250000, wan_tx_bps=420000, tunnel_rx_bps=310000, tunnel_tx_bps=280000),
            dict(id='router-mr3000d', name='MR3000D', role='home', ip='192.168.2.1', arch='armv7l · 2C',
                 wan_iface='eth3', lan_iface='br0', tunnel_iface='f2p-lan', disk_mount='/data',
                 online=True, last_poll_at=NOW, cpu_pct=18.2, mem_pct=46.1, mem_used_mb=103.9, mem_total_mb=225.4,
                 load1=1.42, temp_c=48.5, disk_pct=10.0, uptime_sec=75119, conntrack=319,
                 wan_rx_bps=2400000, wan_tx_bps=880000, tunnel_rx_bps=280000, tunnel_tx_bps=310000),
        ]),
        'fleet/overview': dict(
            generated_at=NOW,
            nodes=[
                dict(spec=dict(id='station', name='Mek-Station', role='hub', arch='x86_64', domain='station.mek',
                               management='local', touch='full', access=dict(ip='192.168.0.129'),
                               paths=dict(mek_root='/srv/mek', log_dir='/srv/mek/logs')),
                     online=True, active_ip='192.168.0.129', mem_pct=42.1, disk_pct=61.0, temp_c=32.5),
                dict(spec=dict(id='lab3090', name='Lab 3090', role='compute', arch='x86_64', domain='lab3090.mek',
                               management='passive', touch='never', access=dict(ip='172.26.222.133'),
                               paths=dict()),
                     online=False, active_ip='172.26.222.133'),
            ],
            services=[
                dict(spec=dict(id='keeper', name='MEK 中心服务', node_id='station', lifecycle='always-on',
                               allow_stop=False, runtime='systemd-user', ports=[8780], web_url='http://keeper.mek:8780'),
                     active=True, state='active', memory_mb=48.2),
            ],
            domains=dict(hub_ip='192.168.0.129', records=[
                dict(fqdn='keeper.mek', target='@hub', kind='service', port=8780, sync_routers=True, notes='MEK 主入口'),
            ]),
            storage=dict(
                tiers=[dict(id='tier0', tier=0, name='Hub SSD', available=True, total_gb=378, used_gb=229, free_gb=149, used_pct=60.5, base_dir='/srv/mek/data/storage')],
                backup_jobs=[dict(id='hub-control-plane', name='控制面快照', schedule='daily 03:30', targets=['tier1-nas', 'tier2-baidupcs'], retention_days=30)],
            ),
            toolchains=dict(toolchains=[dict(id='go-host', name='Go 1.26', target_arch='x86_64', path='/usr/bin/go')]),
            projects=dict(projects=[dict(id='mek-everyday-keeper', name='MEK', category='core-infra', paths=dict(station='/home/mekli/workspace/projects/mek-everyday-keeper'), toolchains=['go-host'], target_nodes=['station'], storage_namespace='keeper')]),
            watchdog=[dict(node_id='mek-host', device_id='win-main', task_name='Mek-Everyday-Keeper-Agent', enabled=True, healthy=True, status='healthy', active_ip='192.168.2.2', last_check_at=NOW)],
        ),
        'fleet/manifest': dict(path='/srv/mek/MANIFEST.md', markdown='# MEK Manifest\n'),
        'fleet/audit': dict(events=[dict(ts=NOW, actor='api', action='manifest.render', target='MANIFEST.md', ok=True, detail='ok')]),
        'storage/list': dict(tier=0, namespace='keeper', objects=[]),
        'journal':dict(entries=[dict(id='note',title='今天',body_md='记录一天',occurred_at=NOW)]),
    }


def check(browser):
    data = fixtures()
    errors, writes, simulations = [], [], []
    main = browser.new_page(viewport={'width': 1440, 'height': 1000}, locale='zh-CN',
                            reduced_motion='reduce', timezone_id='Asia/Shanghai')
    main.set_default_timeout(5000)
    main.on("pageerror", lambda error: errors.append(str(error)))
    main.on("console", lambda msg: errors.append(msg.text) if msg.type == "error" and "401" not in msg.text else None)

    def serve(route):
        request = route.request
        url = urlsplit(request.url)
        if url.hostname != 'keeper.test':
            errors.append('Unexpected external request')
            return route.abort()
        path = url.path.removeprefix('/')
        if not path.startswith('api/v1/'):
            file = STATIC / (path or 'index.html')
            if not file.is_file():
                return route.fulfill(status=404)
            return route.fulfill(path=file, content_type=mimetypes.guess_type(file)[0])
        if request.headers.get('authorization') != 'Bearer demo':
            return route.fulfill(status=401, body='{}')
        path = path[7:]
        if path.startswith('assets/'):
            image = ('<svg xmlns="http://www.w3.org/2000/svg" width="720" height="480">'
                     '<rect width="720" height="480" fill="#183a5c"/><circle cx="360" cy="240" '
                     'r="105" fill="#47e3bc"/></svg>')
            return route.fulfill(content_type='image/svg+xml', body=image)
        if request.method != 'GET':
            payload = request.post_data_json if request.post_data else {}
            writes.append((request.method, path, payload))
            if path == 'sessions/start':
                data['sessions']['sessions'].append(dict(payload, id='active', start_at=NOW))
            if path == 'sessions/stop':
                data['sessions']['sessions'].pop()
            if path == 'energy/config' and 'thermostat' in payload:
                data['energy/ac/model']['policy'].update(payload['thermostat'])
            return route.fulfill(json={'ok': True})
        if path == 'energy/ac/model' and url.query:
            params = parse_qs(url.query)
            simulations.append(params)
            model = data[path]
            decision = dict(model['decision'], action_label='调低设定')
            return route.fulfill(json=dict(model, decision=decision))
        return route.fulfill(json=data.get(path, {}))

    main.route('**/*', serve)
    main.goto('https://keeper.test/')
    find = main.locator

    def shot(name):
        if os.getenv('KEEPER_SHOTS'):
            find('#toast-stack button').evaluate_all("buttons => buttons.forEach(b => b.click())")
            main.screenshot(path=f"/tmp/keeper-{name}.png")

    def synced():
        expect(find('#btn-refresh')).to_have_attribute('aria-busy', 'false')

    def show(path):
        main.evaluate('(r)=>location.hash="/"+r', path)
        route, _, section = path.partition('/')
        expect(find('#view-root')).to_have_attribute('data-view', route)
        expect(find('#view-root')).to_have_attribute('data-section', section)
        synced()
        main.evaluate('() => new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(()=>r(true))))')

    def fits():
        width = main.viewport_size['width']
        assert main.evaluate('document.documentElement.scrollWidth') <= width, (width, main.url)
        assert 'NaN' not in find('#view-root').inner_text(), main.url
        assert not errors, errors

    expect(find('#gate-token')).to_be_visible()
    shot('gate')
    main.fill('#gate-token', 'expired')
    main.click('#gate-save')
    expect(find('#gate-reason')).to_contain_text('401')
    main.fill('#gate-token', 'demo')
    main.click('#gate-save')
    synced()
    expect(find('.sleep-stage')).to_contain_text('7h 00m')
    pages = ('now days memory machines/devices machines/telemetry machines/net '
             'machines/apps home/energy home/ac home/lab')
    for width in (1440, 1024, 390):
        main.set_viewport_size({'width': width, 'height': 1000})
        for route in os.getenv('VIEWS', pages).split():
            show(route)
            fits()
            shot(str(width)+'-'+route.replace('/', '-'))
        print(f'{width}px layouts passed', flush=True)

    show('home/lab')
    expect(find('[data-rule]')).to_have_count(7)
    main.click('[data-rule="4"]')
    expect(find('#rule-info')).to_contain_text('测试说明')
    main.click('#lab-edit')
    expect(find('[data-sim-key]')).to_have_count(11)
    fits()
    shot('390-simulator')
    main.click('#lab-close')
    main.set_viewport_size({'width': 1440, 'height': 1000})
    main.evaluate('scrollTo(0,0)')
    main.click('#btn-theme')
    expect(find('html')).to_have_attribute('data-theme', 'paper')
    shot('light-lab')
    checks = main.evaluate("""async () => {
      const {steadyPower} = await import('/js/viz/thermal.js');
      const {reserve} = await import('/js/viz/instruments.js');
      const {loadFlow} = await import('/js/viz/energy.js');
      const {activityBins} = await import('/js/viz/spine.js');
      const {computeSleep24h} = await import('/js/util/time.js');
      const now = Date.now();
      const ols = {intercept_w:-430, slope_w_per_c:60, low_load_threshold_dt:10};
      const sleep = computeSleep24h([
        {start_at:now-7200000,end_at:now-1800000,tags:['sleep']},
        {start_at:now-3600000,end_at:now,title:'午睡'}
      ]);
      const bins = activityBins([{start_at:-1,end_at:25}],0,40,4,()=>false);
      return [[-1,.5,1,5,10].map(t=>steadyPower(ols,t)),sleep.totalMs,[...bins[0]],
              reserve({current_power:68,avg_daily_power:10}).days,
              reserve({current_power:9,avg_daily_power:10}).days,
              reserve({current_power:50,avg_daily_power:0}).days,
              reserve({current_power:68,avg_daily_power:10,last_ok_ts:1735689600,estimated_days_left:7}).depletion,
              loadFlow({latest_power_rate:.2},{realtime_power_w:600},false).includes('暂不拆分')];
    }""")
    assert checks == [[5, 10, 11, 35, 170], 2*HOUR, [10, 10, 5, 0], 5.8, 0, None, '1/8', True], checks
    main.hover('[data-step="9"]')
    expect(find('#tune-output')).to_contain_text('23.0')
    main.press('#temperature', 'ArrowLeft')
    expect(find('#tune-output')).to_contain_text('22.5')
    main.click('#lab-edit')
    main.fill('#sim-target_eco', '45')
    expect(find('#lab-save-cfg')).to_be_disabled()
    main.evaluate("""() => {
      for (const val of [19,19.5,20]) {
        const range = document.querySelector('[data-drag=target_eco]');
        range.focus();
        range.value = val;
        range.dispatchEvent(new Event('input', {bubbles:true}));
      }
    }""")
    expect(find('#lab-save-cfg')).to_be_enabled()
    expect(find('.verdict-main strong')).to_have_text('调低设定')
    assert len(simulations) == 1 and len(simulations[0]) == 11 and simulations[0]['target_eco'] == ['20']
    assert not writes
    fits()
    shot('light-simulator')
    main.click('#btn-theme')
    expect(find('#simulator')).to_be_visible()
    expect(find('#sim-target_eco')).to_have_value('20')
    main.click('#btn-theme')
    main.click('#lab-save-cfg')
    expect(find('#simulator')).to_be_hidden()
    assert writes[-1][0:2] == ('PUT', 'energy/config')
    config = writes[-1][2]['thermostat']
    assert len(config) == 11 and config['target_temp_eco_c'] == 20
    assert 'dry_run' not in config and 'enabled' not in config
    main.click('[data-fb-kind="comfort"]')
    synced()
    assert writes[-1][:2] == ('POST', 'energy/ac/feedback') and writes[-1][2]['kind'] == 'comfort'
    print('Simulation and policy checks passed', flush=True)

    show('home/ac')
    main.click('#ac-go-lab')
    expect(find('#phase canvas')).to_be_visible()
    show('home/ac')
    main.click('.attr-sheet summary')
    main.click('[data-attr-f=nullonly]')
    expect(find('#attr-results tbody tr')).to_have_count(1)
    main.click('[data-attr-f=all]')
    expect(find('#attr-results tbody tr')).to_have_count(58)
    expect(find('.switch-cell.on[title=boost_mode]')).to_contain_text('强劲模式')
    expect(find('.switch-cell.off[title=fresh_air_power]')).to_contain_text('新风系统')
    main.fill('#ac-attr-search', 'eco')
    main.click('#ac-attr-json-btn')
    expect(find('#attr-results')).to_contain_text('"eco_mode": false')
    show('home/energy')
    shot('light-meter')
    main.click('#flow-day')
    expect(find('#flow-graph')).to_contain_text('全屋日耗')
    main.locator('summary').filter(has_text='告警设置').click()
    main.fill('[name=interval_minutes]', '15')
    main.click('#eng-cfg-form button')
    synced()
    assert writes[-1][2]['sampling'] == {'interval_minutes': 15, 'ac_interval_seconds': 30}
    assert writes[-1][2]['alerts']['low_balance_threshold'] is None
    assert writes[-1][2]['alerts']['enabled'] is True
    show('machines/telemetry')
    main.select_option('#device-lens-select', 'android-rmx3700')
    synced()
    expect(find('#tel-cpu')).to_have_count(0)
    expect(find('#tel-bat canvas')).to_be_visible()
    main.select_option('#device-lens-select', 'router-openwrt8')
    synced()
    expect(find('#tel-rt-router-openwrt8-cpu canvas')).to_be_visible()
    expect(find('#tel-rt-router-openwrt8-wan canvas')).to_be_visible()
    main.select_option('#device-lens-select', '')
    synced()
    show('machines/devices')
    expect(find('#rt-dev-cpu canvas')).to_be_visible()
    expect(find('#rt-dev-net canvas')).to_be_visible()
    show('machines/net')
    main.click('[data-net-metric=loss]')
    expect(find('#net-series-chart canvas')).to_be_visible()
    main.locator('summary').filter(has_text='系统审计').click()
    expect(find('.audit-dot')).to_have_count(8)
    main.click('[data-audit-idx="6"]')
    expect(find('.audit-row.selected')).to_contain_text('检查详情 6')
    main.locator('summary').filter(has_text='压测记录').click()
    expect(find('details').filter(has_text='压测记录')).to_contain_text('52.40 / 46.21')
    show('now')
    shot('light-now')
    main.click('#btn-theme')
    main.press('#spine-svg', 'ArrowLeft')
    expect(find('#spine-hover-readout')).to_contain_text('室外')
    main.press('#spine-svg', 'Enter')
    expect(find('#inspector-drawer')).to_be_visible()
    main.keyboard.press('ArrowRight')
    expect(find('#tab-relations')).to_have_attribute('aria-selected', 'true')
    main.keyboard.press('Escape')
    main.click('#btn-spine-expand')
    show('days')
    expect(find('[data-range="24h"]')).to_have_attribute('aria-pressed', 'true')
    main.wait_for_function('document.querySelector("#tl-preview-frame img")?.complete')
    chart = find('#days-timeline-chart')
    chart.hover()
    main.mouse.wheel(0, -180)
    main.wait_for_selector('#days-timeline-chart[data-zoomed]')
    expect(find('#tl-brush-btn')).to_have_attribute('aria-pressed', 'true')
    dz_start = lambda: main.evaluate('echarts.getInstanceByDom(document.getElementById("days-timeline-chart")).getOption().dataZoom[0].start')
    z0 = dz_start()
    box = chart.bounding_box()
    main.mouse.move(box['x'] + 180, box['y'] + 80)
    main.mouse.down()
    main.mouse.move(box['x'] + 340, box['y'] + 80, steps=5)
    expect(find('.tl-drag-band')).to_be_visible()
    main.mouse.up()
    expect(find('#backfill-modal')).to_be_visible()
    assert abs(dz_start() - z0) < 1e-4, f'Brush mode should not pan timeline ({z0} -> {dz_start()})'
    main.click('#bf-cancel')
    expect(find('#backfill-modal')).to_be_hidden()

    # Right-drag pans timeline even while Brush mode stays active
    main.mouse.move(box['x'] + 340, box['y'] + 80)
    main.mouse.down(button='right')
    main.mouse.move(box['x'] + 240, box['y'] + 80, steps=5)
    main.mouse.up(button='right')
    expect(find('#backfill-modal')).to_be_hidden()
    z_right = dz_start()
    assert z_right > z0 + 0.5, f'Right-drag should pan timeline ({z0} -> {z_right})'

    # Switch to Pan mode: dragging right pulls earlier timeline into view without opening modal
    main.click('#tl-pan-btn')
    expect(find('#tl-pan-btn')).to_have_attribute('aria-pressed', 'true')
    main.mouse.move(box['x'] + 180, box['y'] + 80)
    main.mouse.down()
    main.mouse.move(box['x'] + 340, box['y'] + 80, steps=5)
    main.mouse.up()
    expect(find('#backfill-modal')).to_be_hidden()
    z1 = dz_start()
    assert z1 < z_right - 0.5, f'Pan mode should shift timeline left ({z_right} -> {z1})'

    # Even in Pan mode, Shift+drag draws selection range without moving timeline
    main.keyboard.down('Shift')
    main.mouse.move(box['x'] + 180, box['y'] + 80)
    main.mouse.down()
    main.mouse.move(box['x'] + 340, box['y'] + 80, steps=5)
    expect(find('.tl-drag-band')).to_be_visible()
    main.mouse.up()
    main.keyboard.up('Shift')
    expect(find('#backfill-modal')).to_be_visible()
    assert abs(dz_start() - z1) < 1e-4, f'Shift+drag should not pan timeline ({z1} -> {dz_start()})'
    main.click('#bf-cancel')
    expect(find('#backfill-modal')).to_be_hidden()

    main.click('#tl-brush-btn')
    chart.click(position={'x': 460, 'y': 42})
    expect(find('#backfill-modal')).to_be_visible()
    main.click('[data-preset-title="睡觉"]')
    for key, value in [('start-date', '2025-01-01'), ('end-date', '2025-01-01'),
                       ('start-time', '23:30'), ('end-time', '07:30')]:
        main.fill('#bf-'+key, value)
    main.click('#bf-save')
    expect(find('#backfill-modal')).to_be_hidden()
    synced()
    method, path, body = writes[-1]
    assert (method, path) == ('POST', 'sessions/backfill') and 'sleep' in body['tags']
    assert body['end_at']-body['start_at'] == 8*HOUR
    main.click('#focus-menu')
    main.fill('#rail-focus-input', '测试')
    main.click('#rail-focus-toggle')
    expect(find('#focus-label')).to_have_text('专注中')
    synced()
    main.click('#focus-menu')
    main.click('#rail-focus-toggle')
    expect(find('#focus-label')).to_have_text('开始专注')
    synced()
    assert [w[1] for w in writes[-2:]] == ['sessions/start', 'sessions/stop']
    print('Energy, devices, spine, zoom, backfill and focus passed', flush=True)

    show('memory')
    main.click('[data-open-lb="sample-0"]')
    main.keyboard.press('ArrowRight')
    expect(find('#lb-title')).to_contain_text('2 / 3')
    main.wait_for_function('document.querySelector("#lb-img").naturalWidth === 720')
    main.select_option('#lb-ann-kind', 'ocr')
    main.fill('#lb-ann-content', '文字')
    main.click('#lb-ann-save')
    expect(find('#lb-notes-count')).to_have_text('2')
    assert writes[-1][2]['target_id'] == 'sample-1' and writes[-1][2]['kind'] == 'ocr'
    synced()
    main.click('#lb-to-journal')
    synced()
    expect(find('#jrn-body')).to_have_value('![快照](keeper://asset/sample-1)')
    main.fill('#jrn-title', '日记测试')
    main.fill('#jrn-tags', '学习, 生活')
    find('[data-jrn-ins^="keeper://app"]').first.click()
    main.click('#btn-theme')
    expect(find('#jrn-title')).to_have_value('日记测试')
    expect(find('#jrn-preview .app-ref-pill')).to_be_visible()
    main.click('#jrn-preview img')
    main.keyboard.press('Escape')
    expect(find('#lightbox-modal')).to_be_hidden()
    main.click('#jrn-save')
    expect(find('#jrn-body')).to_have_count(0)
    assert writes[-1][:2] == ('POST', 'journal')
    assert writes[-1][2]['tags'] == ['学习', '生活']
    main.click('.jrn-edit-btn')
    main.fill('#jrn-body', '编辑内容')
    main.press('#jrn-body', 'Control+s')
    expect(find('#jrn-body')).to_have_count(0)
    assert writes[-1][0:2] == ('PUT', 'journal/note') and writes[-1][2]['body_md'] == '编辑内容'
    print('Lightbox, annotations and journal passed', flush=True)
    data.update({'devices': {}, 'sessions': {}, 'query/timeline': {}, 'query/insights': {},
                 'energy/overview': {}, 'energy/ac/detail': {}, 'energy/ac/model': {},
                 'query/metrics': {}, 'net/links/overview': {}, 'routers/overview': {}, 'query/assets': {}, 'journal': {}})
    main.set_viewport_size({'width': 360, 'height': 800})
    for route in pages.split():
        show(route)
        fits()
    assert not errors, errors
    print('Empty states passed', flush=True)


if __name__ == '__main__':
    with sync_playwright() as p:
        b = p.chromium.launch()
        check(b)
        b.close()
