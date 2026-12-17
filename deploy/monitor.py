"""Render isolated, unprivileged ping workers. Node egress uses the cluster's normal SNAT."""
import json, sys
from pathlib import Path

context, image = sys.argv[1:]
assert context in ('central','edge-2') and '@sha256:' in image
central = context == 'central'
node = 'node-1' if central else context
name = 'tablet-monitor'
labels = dict(app=name)
targets = json.loads(Path(__file__).with_name('targets.json').read_text())
def secret(var, key):
    keyref = dict(name='tablet-core' if central else 'hmi-mdmesh',key=key)
    return dict(name=var,valueFrom=dict(secretKeyRef=keyref))
env = [dict(name='SOURCE',value=context),dict(name='TARGETS',value=json.dumps(targets))]
env += [secret('TABLET_METRICS_TOKEN','metrics')] if central else [
    secret('MDM_LOGIN','MONITOR_LOGIN'), secret('MDM_PASSWORD','MONITOR_PASSWORD')]
container = dict(name=name,image=image,env=env,command=['/monitor'],ports=[dict(containerPort=9118)],
    securityContext=dict(allowPrivilegeEscalation=False,readOnlyRootFilesystem=True,capabilities=dict(drop=['ALL'])),
    readinessProbe=dict(tcpSocket=dict(port=9118),periodSeconds=5),
    resources=dict(requests=dict(cpu='5m',memory='12Mi'),limits=dict(cpu='150m',memory='64Mi')))
pod = dict(automountServiceAccountToken=False,nodeSelector={'kubernetes.io/hostname':node},
    securityContext=dict(runAsNonRoot=True,runAsUser=65532,runAsGroup=65532,
        seccompProfile=dict(type='RuntimeDefault'),sysctls=[dict(name='net.ipv4.ping_group_range',value='65532 65532')]),
    imagePullSecrets=[dict(name='gitlab-registry' if central else 'hmi-registry')],containers=[container])
if central:
    pod['tolerations']=[dict(key='sokol.scada/restricted',operator='Equal',value='true',effect='NoSchedule')]
deployment = dict(apiVersion='apps/v1',kind='Deployment',metadata=dict(name=name),
    spec=dict(replicas=1,selector=dict(matchLabels=labels),template=dict(metadata=dict(labels=labels),spec=pod)))
service = dict(apiVersion='v1',kind='Service',metadata=dict(name=name,annotations={
    'prometheus.io/scrape':'true','prometheus.io/port':'9118','prometheus.io/path':'/metrics'}),
    spec=dict(selector=labels,ports=[dict(port=9118)]))
prom = {'app.kubernetes.io/name':'prometheus','app.kubernetes.io/component':'server'} if central else {'app':'prometheus'}
source = dict(namespaceSelector=dict(matchLabels={'kubernetes.io/metadata.name':'scada-monitor' if central else 'scada-edge-monitor'}),
              podSelector=dict(matchLabels=prom))
policy=dict(apiVersion='networking.k8s.io/v1',kind='NetworkPolicy',metadata=dict(name=name),
    spec=dict(podSelector=dict(matchLabels=labels),policyTypes=['Ingress'],
              ingress=[{'from':[source],'ports':[dict(protocol='TCP',port=9118)]}]))
# The HMI namespace denies egress by default. Permit only the fixed tablet /32s.
# Standard NetworkPolicy has no ICMP port selector.
if not central:
    policy['spec'].update(policyTypes=['Ingress','Egress'],egress=[
        {'to':[dict(ipBlock=dict(cidr=d['ip']+'/32')) for d in targets]}])
print(json.dumps(dict(apiVersion='v1',kind='List',items=[policy,service,deployment])))
