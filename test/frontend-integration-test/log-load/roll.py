# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
import json, os, subprocess, sys, time, urllib.request, urllib.error
from concurrent.futures import ThreadPoolExecutor

api, store = sys.argv[1:]
multi = os.environ['MODE']=='multi'
def k(*args, data=None):
    return subprocess.check_output(['kubectl',*args],input=json.dumps(data) if data else None,text=True,timeout=140).strip()
def apply(doc):
    k('apply','-f','-',data=doc)
def emit(**row):
    print(json.dumps(row))
def deploy(proxy):
    env=dict(ENABLE_AUTHZ=str(multi).lower(),DEPLOYMENT='KUBEFLOW' if multi else '',
             ML_PIPELINE_SERVICE_HOST=api,ML_PIPELINE_SERVICE_PORT='8888',ARGO_ARCHIVE_LOGS='true',
             STREAM_LOGS_FROM_SERVER_API=str(proxy).lower(),MINIO_HOST=store,MINIO_NAMESPACE='',MINIO_PORT='8333')
    if proxy:
        env.update(MINIO_ACCESS_KEY='',MINIO_SECRET_KEY='',KUBECONFIG='/app/empty-config')
    container=dict(name='server',image='kfp-log-ui:local',imagePullPolicy='Never',
        env=[dict(name=a,value=b) for a,b in env.items()],
        readinessProbe=dict(tcpSocket=dict(port=3000),periodSeconds=2),
        lifecycle={'preStop':{'exec':{'command':['sleep','4']}}})
    if proxy:
        container['volumeMounts']=[dict(name='empty',mountPath='/app/empty-config',subPath='config')]
    spec=dict(serviceAccountName='isolated' if proxy else 'logs-api',automountServiceAccountToken=not proxy,
              containers=[container],terminationGracePeriodSeconds=8)
    if proxy: spec['volumes']=[dict(name='empty',configMap=dict(name='empty'))]
    apply(dict(apiVersion='apps/v1',kind='Deployment',metadata=dict(name='logui'),spec=dict(
      replicas=2,minReadySeconds=4,selector=dict(matchLabels=dict(app='logui')),
      strategy=dict(type='RollingUpdate',rollingUpdate=dict(maxSurge=1,maxUnavailable=0)),
      template=dict(metadata=dict(labels=dict(app='logui',reader='api' if proxy else 'direct')),spec=spec))))
def wait():
    k('rollout','status','deployment/logui','--timeout=120s')
def probe(ip,run,pod,tenant='a',status=200,deleted=False):
    url=f'http://{ip}:3000/pipeline/k8s/pod/logs?runid={run}&podname={pod}&podnamespace=logs-{run[-1]}'
    req=urllib.request.Request(url,headers={'kubeflow-userid':tenant+'@example.test','Accept-Encoding':'identity'})
    try:
        res=urllib.request.urlopen(req,timeout=12)
    except urllib.error.HTTPError as err: res=err
    body=res.read()
    src='past' if deleted or run.startswith('imported') else 'live'
    expected=(f'{src}-{run[-1]}-{pod:<120}\n'*(32 if pod=='live-pod' else 2048)).encode()
    emit(run=run,pod=pod,tenant=tenant,status=res.status,expected=status,bytes=len(body),source=src)
    assert res.status==status and (body==expected if status==200 else b'live-b-' not in body and b'past-b-' not in body)
def check(proxy,deleted=False):
    pods=json.loads(k('get','pod','-l','app=logui','-o','json'))['items']
    alive=[p for p in pods if not p['metadata'].get('deletionTimestamp')]
    assert len(alive)==2
    for p in alive:
        ip=p['status']['podIP']
        assert p['metadata']['labels']['reader']==('api' if proxy else 'direct')
        if proxy:
            assert not p['spec']['automountServiceAccountToken']
            code="""const fs=require('fs');const net=require('net');
            if(fs.existsSync('/var/run/secrets/kubernetes.io/serviceaccount/token')||process.env.MINIO_SECRET_KEY)process.exit(1);
            const test=(host,port)=>new Promise(resolve=>{const s=net.connect(port,host);
              const end=x=>{s.destroy();resolve(x)};s.setTimeout(1800,()=>end(false));s.on('error',()=>end(false));s.on('connect',()=>end(true))});
            Promise.all([test(process.env.MINIO_HOST,8333),test(process.env.KUBERNETES_SERVICE_HOST,443),test(process.env.ML_PIPELINE_SERVICE_HOST,8888)]).then(v=>console.log(JSON.stringify(v)))"""
            checks=json.loads(k('exec',p['metadata']['name'],'--','node','-e',code))
            emit(store=checks[0],kubernetes=checks[1],backend=checks[2])
            assert checks[2] and not checks[0]
        for pod in ['live-pod','init-driver']:
            probe(ip,'run-a',pod,deleted=deleted)
            probe(ip,'imported-a',pod)
        if multi: probe(ip,'run-b','live-pod','a',403)
def transition(action):
    with ThreadPoolExecutor(1) as pool:
        action()
        done=pool.submit(wait)
        attempts=0
        while not done.done():
            text=k('-n','logs-b','exec','live-pod','--','wget','-qO-','--header','kubeflow-userid: a@example.test',f'http://{service}:3000/pipeline/k8s/pod/logs?runid=run-a&podname=live-pod&podnamespace=logs-a')
            assert text==(('live-a-'+'live-pod'.ljust(120)+'\n')*32).strip()
            attempts+=1
            time.sleep(.6)
        done.result()
        emit(transitionReads=attempts)
        assert attempts
k('create','serviceaccount','isolated')
empty={'apiVersion':'v1','kind':'Config','current-context':'test','contexts':[dict(name='test',context=dict(cluster='test',user='test'))],'clusters':[dict(name='test',cluster=dict(server='http://127.0.0.1:1'))],'users':[dict(name='test',user={})]}
apply(dict(apiVersion='v1',kind='ConfigMap',metadata=dict(name='empty'),data=dict(config=json.dumps(empty))))
apply(dict(apiVersion='networking.k8s.io/v1',kind='NetworkPolicy',metadata=dict(name='isolated-ui'),spec=dict(
    podSelector=dict(matchLabels=dict(app='logui',reader='api')),policyTypes=['Egress'],
    egress=[dict(to=[dict(podSelector=dict(matchLabels={'log-backend':'yes'}))],ports=[dict(protocol='TCP',port=8888)])])))
apply(dict(apiVersion='v1',kind='Service',metadata=dict(name='logui'),spec=dict(selector=dict(app='logui'),ports=[dict(port=3000,targetPort=3000)])))
service=k('get','svc','logui','-o','jsonpath={.spec.clusterIP}')
deploy(False)
wait()
check(False)
transition(lambda:deploy(True))
check(True)
transition(lambda:k('rollout','undo','deployment/logui'))
check(False)
transition(lambda:deploy(True))
check(True)
k('-n','logs-a','delete','pod','live-pod','init-driver','--grace-period=1','--timeout=90s')
check(True,True)
emit(complete=True)
