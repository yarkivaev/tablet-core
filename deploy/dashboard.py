"""Render a Grafana dashboard for the existing sidecar, without Grafana credentials."""
import json
dashboard = dict(uid="tablet-fleet", title="Планшеты · SCADA и Оперативный контроль", tags=["tablets","production"],
    schemaVersion=39, editable=False, timezone="browser", refresh="30s", time={"from":"now-6h","to":"now"},
    links=[dict(title="Реестр планшетов", type="link", url="https://scada.svsokol.ru/tablets/",targetBlank=True)],
    templating=dict(list=[dict(name="device",label="Планшет",type="query",datasource={"uid":"prometheus","type":"prometheus"},
        query='label_values({__name__=~"tablet_info|tablet_probe_up"}, device)',multi=True,includeAll=True,allValue=".*",refresh=2,
        current={"text":"Все","value":"$__all"})]),panels=[])
panels=dashboard['panels']
def panel(title,kind,x,y,w,h,series=(),unit="short",thresholds=None,description="",options=None):
    source="loki" if kind=="logs" else "prometheus"
    ds=dict(type=source,uid=source)
    targets=[]
    for i,(expr,legend) in enumerate(series):
        targets.append(dict(refId=chr(65+i),expr=expr.replace('@','device=~"${device:regex}"'),
            datasource=ds,legendFormat=legend,instant=kind=='stat',range=kind!='stat',queryType='range'))
    defaults=dict(unit=unit,noValue="Нет данных",color=dict(mode="palette-classic"))
    if thresholds:
        defaults.update(color=dict(mode="thresholds"),thresholds=dict(mode="absolute",
            steps=[dict(value=v,color=c) for v,c in thresholds]))
    panels.append(dict(id=len(panels)+1,title=title,type=kind,gridPos=dict(x=x,y=y,w=w,h=h),
        datasource=ds,description=description,targets=targets,options=options or {},
        fieldConfig=dict(defaults=defaults,overrides=[])))
def row(name,y):
    panels.append(dict(id=len(panels)+1,type="row",collapsed=False,panels=[],title=name,gridPos=dict(x=0,y=y,w=24,h=1)))
def stat(name,x,y,q,unit='short',limits=None,legend='{{device}}',width=6,desc='',text='auto'):
    panel(name,'stat',x,y,width,5,[(q,legend)],unit,limits,desc,dict(reduceOptions=dict(calcs=['lastNotNull'],values=False),
        orientation='auto',colorMode='background_solid' if limits else 'value',graphMode='none',textMode=text))
good=[(None,'red'),(1,'green')]
bad=[(None,'green'),(1,'red')]
battery=[(None,'red'),(15,'orange'),(30,'green')]
row("Текущее состояние",0)
stat("На связи",0,1,'sum(tablet_online{@})',legend='Онлайн')
stat("Без связи · более 90 с",6,1,'sum(1 - tablet_online{@})',limits=bad,legend='Офлайн')
stat("Последний сигнал",12,1,'time() - tablet_last_seen_seconds{@}','s',[(None,'green'),(60,'orange'),(90,'red')])
stat("Заряд по последнему отчёту",18,1,'tablet_battery_percent{@}','percent',battery)
stat("Назначение · APK · загруженная сборка",0,6,'tablet_info{@}',legend='{{device}} · {{app}} / {{profile}} · {{apk}} · {{build}}',width=12,text='name')
stat("Экран",12,6,'tablet_screen_active{@}',legend='{{device}} · {{screen}}',text='name')
stat("Возраст данных MDMesh",18,6,'time() - tablet_mdm_last_seen_seconds{@}','s',[(None,'green'),(600,'orange'),(1200,'red')])
def graph(name,x,y,series,unit='short',desc=''):
    panel(name,'timeseries',x,y,12,8,series,unit,None,desc,dict(legend=dict(displayMode='list',placement='bottom',showLegend=True),tooltip=dict(mode='multi',sort='desc')))
def metric(name,legend='{{device}}'):return ('tablet_'+name+'{@}',legend)
row("Сеть · центральный узел 192.168.5.22 и edge-2 192.168.5.97",11)
p='{{device}} · {{source}}'
graph("Потеря пакетов",0,12,[metric("ping_loss_ratio",p)],'percentunit',"Последняя серия из пяти запросов ICMP. Пропуск измерений не равен 100% потери.")
graph("Среднее время ответа",12,12,[metric("ping_seconds",p)],'s')
graph("Максимальная задержка",0,20,[metric("ping_max_seconds",p)],'s')
graph("Дубли ответов за серию",12,20,[metric("ping_duplicates",p)])
graph("Уровень сигнала Wi-Fi",0,28,[metric("wifi_rssi_dbm")],'dBm')
graph("Скорость подключения Wi-Fi, Мбит/с",12,28,[metric("wifi_link_mbps")])
row("Оборудование · последний отчёт MDMesh",36)
graph("Заряд",0,37,[metric("battery_percent")],"percent")
graph("Внешнее питание",12,37,[metric("power_connected")],"bool_on_off")
graph("Температура аккумулятора",0,45,[metric("temperature_celsius")],"celsius")
graph("Свободная память и хранилище",12,45,[metric('free_ram_bytes','{{device}} · ОЗУ'),metric('free_storage_bytes','{{device}} · диск')],"bytes")
graph("Время работы Android",0,53,[metric("uptime_seconds")],"s")
graph("Смены точки доступа и перезапуски за час",12,53,[('increase(tablet_ap_changes_total{@}[1h])','{{device}} · Wi-Fi'),('increase(tablet_reboots_total{@}[1h])','{{device}} · Android')])
graph("Экран включён и киоск активен",0,61,[metric('display_on','{{device}} · экран'),metric('kiosk_active','{{device}} · киоск')],'bool_on_off')
graph("Доступность приложения",12,61,[metric('online')],"bool_on_off")
row("Приложения · события и длительность загрузки требуют клиента с телеметрией",69)
graph("Готовность и отклик интерфейса",0,70,[metric("ready","{{device}} · готов"),metric('ui_responsive','{{device}} · отвечает')],'bool_yes_no')
graph("Время загрузки приложения",12,70,[metric('load_seconds')],'s')
graph("Ввод и решения за 10 минут",0,78,[('increase(tablet_events_total{@,action=~"form|input|cancel|save"}[10m])','{{device}} · {{action}}')])
graph("Ошибки и зависания за 10 минут",12,78,[('increase(tablet_events_total{@,action=~".*_error|stall"}[10m])','{{device}} · {{action}}')])
graph("Неотправленные решения SCADA и выполняемые записи ОК",0,86,[metric('pending_writes')])
graph("Состояние формы",12,86,[metric('phase','{{device}} · {{phase}}')])
graph("Результат команды обновления",0,94,[metric('refresh','{{device}} · {{outcome}}')])
graph("Сбор данных",12,94,[metric('probe_up',p),metric('mdm_up','{{device}} · MDM'),('tablet_registry_up','Tablet Core')],'bool_yes_no')
panel("Журнал действий и ошибок · Loki","logs",0,102,24,12,[(r'{namespace="scada-prod-apps",container=~"registry|tablet-monitor"} |= "tablet." | json | @','')],options=dict(showTime=True,wrapLogMessage=True,sortOrder='Descending'))
graph("События Android за час",0,114,[('increase(tablet_android_events_total{@}[1h])','{{device}} · {{action}}')])
graph("Возраст последних данных приложения",12,114,[('time() - tablet_last_seen_seconds{@}','{{device}}')],"s")
panels.append(dict(id=37,type="alertlist",title="Активные оповещения планшетов",gridPos=dict(x=0,y=6,w=24,h=6),
    options=dict(alertInstanceLabelFilter='{service="tablet-core"}',maxItems=20,groupMode='default',sortOrder=1,
        stateFilter=dict(firing=True,pending=True,noData=True,error=True,normal=False))))
for item in panels[:-1]:
    if item['gridPos']['y']>=6: item['gridPos']['y']+=6
panels.sort(key=lambda item:(item['gridPos']['y'],item['gridPos']['x']))
print(json.dumps(dict(apiVersion="v1",kind="ConfigMap",metadata=dict(name="grafana-tablet-fleet",labels={"grafana_dashboard":"1"}),
    data={"tablet-fleet.json":json.dumps(dashboard,ensure_ascii=False)}),ensure_ascii=False))
