"""Provision only the dedicated tablet group. No changes to shared receivers or default policy."""
import json, sys, subprocess
from collections import defaultdict
folder='tablet-fleet-health'
group='tablet-fleet'
rules=[]
def rule(uid,title,expr,panel,duration='3m',severity='warning',missing='OK'):
    datasource={'uid':'prometheus','type':'prometheus'}
    data=[dict(refId='A',relativeTimeRange={'from':600,'to':0},datasourceUid='prometheus',
        model=dict(refId='A',expr=expr,instant=True,range=False,datasource=datasource,intervalMs=15000,maxDataPoints=43200)),
        dict(refId='B',relativeTimeRange={'from':0,'to':0},datasourceUid='__expr__',
        model=dict(refId='B',type='threshold',expression='A',datasource={'type':'__expr__','uid':'__expr__'},
          conditions=[dict(type='query',query={'params':['B']},operator={'type':'and'},
              reducer={'type':'last','params':[]},evaluator={'type':'gt','params':[0]})]))]
    rules.append(dict(uid='tablets-'+uid,orgID=1,title=title,folderUID=folder,ruleGroup=group,
        condition='B',data=data,noDataState=missing,execErrState='Error',isPaused=False,
        labels={'severity':severity,'service':'tablet-core'},
        annotations=dict(summary=title+' {{ $labels.device }}',__dashboardUid__='tablet-fleet',__panelId__=str(panel)),
        **{'for':duration}))
rule('offline','Нет связи с приложением','1 - max by(device)(tablet_online)',3,'2m','critical')
rule('unready','Экран не готов или завис','1 - min by(device)({__name__=~"tablet_ready|tablet_ui_responsive"})',26)
rule('power','Заряд ниже 15% без питания','max by(device)((tablet_battery_percent < bool 15) and on(device) (tablet_power_connected == 0) and on(device) (time()-tablet_mdm_last_seen_seconds < 900))',17,'1m','critical')
rule('network','Потери ICMP выше 20% или задержка выше 1 с','max by(device,source)((avg_over_time(tablet_ping_loss_ratio[5m]) > bool 0.2)) + on(device,source) (max by(device,source)(avg_over_time(tablet_ping_seconds[5m]) > bool 1) or on(device,source) (max by(device,source)(tablet_probe_up)*0))',12)
rule('mdm','Нет отчёта MDMesh более 15 минут','max by(device)(time()-tablet_mdm_last_seen_seconds > bool 900)',8)
rule('queue','Остались неотправленные записи','max by(device)(tablet_pending_writes)',30,'5m')
rule('error','Серия ошибок приложения','sum by(device)(increase(tablet_events_total{action=~".*_error|stall"}[10m])) >= bool 3',29,'1m')
rule('update','Ошибка обновления или не применено назначение','max by(device)((1-tablet_config_applied) or (tablet_refresh{outcome="error"}))',32,'5m')
rule('coverage','Нет данных мониторинга планшетов','(1-min(tablet_registry_up)) or absent(tablet_registry_up)',33,'2m','critical','Alerting')
rule('probe','Не работает сбор ICMP или MDMesh','1-min by(device,source)({__name__=~"tablet_probe_up|tablet_mdm_up|tablet_mdm_events_up"})',33,'3m')
rule('temperature','Аккумулятор нагрелся выше 45 °C','max by(device)((tablet_temperature_celsius > bool 45) and on(device) (time()-tablet_mdm_last_seen_seconds < 900))',19,'5m')
rule('storage','Свободно меньше 500 МиБ','max by(device)(tablet_free_storage_bytes < bool 524288000)',20,'10m')
rule('wifi','Слабый сигнал Wi-Fi','max by(device)((tablet_wifi_rssi_dbm < bool -75) and on(device) (time()-tablet_mdm_last_seen_seconds < 900))',14,'10m')
rule('sources','Пропал источник метрик планшетов','(count(count by(source)(tablet_probe_up)) < bool 2) + (absent(tablet_mdm_up) or vector(0))',33,'3m','critical','Alerting')

# Minimize the number of simultaneous SQLite transactions in shared Grafana.
# Evaluate each duration class once. Keep the operator-facing condition on each
# alert instance and omit normal per-device series from Grafana state history.
checks=rules
rules=[]
groups=defaultdict(list)
for check in checks:
    critical=check['labels']['severity']=='critical'
    bucket='critical' if critical else 'hardware' if check['for']=='10m' else 'service'
    message=json.dumps(check['title'],ensure_ascii=False)
    expr=check['data'][0]['model']['expr']
    groups[bucket].append(f'label_replace((({expr}) > 0), "reason", {message}, "device", ".*")')
for bucket,title,delay,severity,panel in [
    ('critical','Связь и питание','2m','critical',2),
    ('service','Сеть и работа приложения','3m','warning',26),
    ('hardware','Состояние оборудования','10m','warning',17)]:
    query=' or '.join(groups[bucket])+' or vector(0)'
    rule(bucket+'-group',title,query,panel,delay,severity)
    rules[-1]['annotations']['summary']='{{ $labels.reason }} · {{ $labels.device }} {{ $labels.source }}'

def api(method,path,payload=None):
    command=['kubectl','--context','central','-n','scada-monitor','exec','-i','deploy/grafana','-c','grafana','--','sh','-c',
        'curl -sS -w "\\n%{http_code}" -u "$GF_SECURITY_ADMIN_USER:$GF_SECURITY_ADMIN_PASSWORD" -H "Content-Type: application/json" -X "$1" '+('--data-binary @- ' if payload is not None else '')+'"http://127.0.0.1:3000/api/$2"', 'grafana',method,path]
    result=subprocess.run(command,input=json.dumps(payload) if payload is not None else '',capture_output=True,text=True,check=True)
    body,status=result.stdout.rstrip().rsplit('\n',1)
    if status=='404' and method=='GET':return None
    if not status.startswith('2'):raise RuntimeError((path,status,body[:400]))
    return json.loads(body)
if __name__=='__main__':
    body=dict(title=group,folderUid=folder,interval=60,rules=rules)
    if sys.argv[1:]==['--apply']:
        if not api('GET','folders/'+folder):
            api('POST','folders',dict(title='Планшеты',uid=folder))
        path='v1/provisioning/folder/'+folder+'/rule-groups/'+group
        existing=api('GET',path)
        if existing and not {r['uid'] for r in existing['rules']} <= {r['uid'] for r in rules+checks}:
            raise RuntimeError('Unexpected rules in group')
        api('PUT',path,body)
        actual=api('GET',path)
        assert {r['uid'] for r in actual['rules']} == {r['uid'] for r in rules}
        print('Verified',len(actual['rules']),'rules')
    else:print(json.dumps(body,ensure_ascii=False))
