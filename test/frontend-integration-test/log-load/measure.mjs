// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0

import { execFile, fork } from 'node:child_process';
import { once } from 'node:events';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { promisify } from 'node:util';

const burst = process.env.BURST === '1';
import { openFollow } from './gates.mjs';
import { writeFileSync } from 'node:fs';
const submit = process.env.WRITE_PHASE === '1';
const pathMode = process.env.PLACEMENT;
const submitted = new Set();
const exec = promisify(execFile);
async function usage() {
  const { stdout } = await exec(
    'kubectl',
    ['get', '--raw', '/api/v1/nodes/' + process.env.LOAD_NODE + '/proxy/stats/summary'],
    { timeout: 5000 },
  );
  return Object.fromEntries(
    JSON.parse(stdout)
      .pods.filter((p) => /^(api-|logs-db|archive|kube-apiserver)/.test(p.podRef.name))
      .map((p) => [
        p.podRef.name,
        {
          time: p.cpu.time,
          cpuNs: p.cpu.usageCoreNanoSeconds,
          rss: p.memory.rssBytes,
          rx: p.network.rxBytes,
          tx: p.network.txBytes,
        },
      ]),
  );
}

const [standalone, multi, storage, tmp] = process.argv.slice(2);
const origin = (port) => Number.isInteger(port) ? 'http://127.0.0.1:' + port : 'http://' + port + ':8888';
const expected = new Map();

function logCase(i, tenant) {
  const past = i % 4 >= 2;
  const large = i % 2 === 1;
  const pod = large ? 'init-driver' : 'live-pod';
  const run = (past ? 'imported-' : 'run-') + tenant;
  const source = past ? 'past' : 'live';
  const key = [source, tenant, pod].join('-');
  if (!expected.has(key)) {
    const line = source + '-' + tenant + '-' + pod.padEnd(120) + '\n';
    expected.set(key, Buffer.from(line.repeat(large ? 2048 : 32)));
  }
  return {
    op: 'log',
    tenant,
    source,
    pod,
    key,
    path:
      '/pipeline/k8s/pod/logs?runid=' + run + '&podname=' + pod + '&podnamespace=logs-' + tenant,
  };
}

function control(op, tenant, wide=false) {
  if (op === 'submit') {
    // Same inline pipeline shape as the API server's one-off run fixture.
    const data = {
      display_name: 'log-load-' + crypto.randomUUID(),
      namespace: 'logs-' + tenant,
      runtime_config: {},
      pipeline_spec: {
        pipelineInfo: { name: 'log-load' },
        schemaVersion: '2.1.0',
        root: {
          dag: {
            tasks: {
              echo: { taskInfo: { name: 'echo' }, componentRef: { name: 'comp-echo' } },
            },
          },
        },
        components: { 'comp-echo': { executorLabel: 'exec-echo' } },
        deploymentSpec: {
          executors: {
            'exec-echo': { container: { image: 'busybox:1.37', command: ['echo', 'hello'] } },
          },
        },
      },
    };
    return { op, tenant, wide, path: '/apis/v2/runs', data };
  }
  const sort = '&sort_by=created_at%20' + (wide ? 'desc' : 'asc') + '&page_size=4';
  const path = op === 'list' ? '?namespace=logs-' + tenant + sort : '/run-' + tenant + '/tasks';
  return { op, tenant, wide, path: '/apis/v2/runs' + path };
}

async function read(url, spec) {
  const { op, tenant, path, key, source, pod } = spec;
  const row = { op, tenant, source, pod };
  const start = performance.now();
  try {
    const res = await fetch(url + path, {
      headers: {
        'kubeflow-userid': tenant + '@example.test',
        'accept-encoding': 'identity',
        ...(spec.id && {'X-Probe-Id':spec.id}),
        ...(spec.data && { 'content-type': 'application/json' }),
      },
      ...(spec.data && { method: 'POST', body: JSON.stringify(spec.data) }),
      signal: AbortSignal.timeout(8000),
      redirect: 'error',
    });
    row.status = res.status;
    row.retry = res.headers.get('retry-after') ?? undefined;
    const chunks = [];
    for await (const chunk of res.body) {
      row.first ??= performance.now() - start;
      chunks.push(chunk);
    }
    row.ms = performance.now() - start;
    const body = Buffer.concat(chunks);
    row.bytes = body.length;
    if (res.status !== 200) row.error = 'HTTP ' + res.status;
    else if (op === 'log') {
      if (!body.equals(expected.get(key))) row.error = 'wrong content';
    } else if (op === 'submit') {
      const run = JSON.parse(body);
      if (!run.run_id || submitted.has(run.run_id) || run.display_name !== spec.data.display_name) {
        row.error = 'invalid submission response';
      } else {
        submitted.add(run.run_id);
      }
    } else {
      const data = JSON.parse(body);
      const items = op === 'list' ? data.runs : data.tasks;
      if (op === 'list' && spec.wide) {
        // Standalone lists both namespaces. Ties can come back in either order.
        const ids = mode === 'multi'
          ? [256,255,254,253].map(i=>'fixed-logs-'+tenant+'-'+i)
          : [256,255].flatMap(i=>['a','b'].map(ns=>'fixed-logs-'+ns+'-'+i));
        if (JSON.stringify(items?.map(item=>item.run_id).sort()) !== JSON.stringify(ids.sort())) {
          row.error='wrong wide page';
        }
      } else if (!items?.some((item) => item.run_id === 'run-' + tenant)) row.error = 'missing fixture';
    }
  } catch (e) {
    row.error = e.cause?.code ?? e.name;
    row.ms = performance.now() - start;
  }
  return row;
}

async function benchmark(mode, api, reader) {
  const child = fork(new URL('./ui.mjs', import.meta.url), [api, storage, tmp, mode, reader], {
    stdio: ['ignore', 2, 2, 'ipc'],
  });
  try {
    const startup = await Promise.race([once(child, 'message'), once(child, 'exit')]);
    assert(startup[0]?.port, 'UI failed to start');
    const ui = origin(startup[0].port);
    const backend = origin(api);
    const errors = [];
    for (const tenant of ['a', 'b']) {
      for (const spec of [
        control('list', tenant),
        control('tasks', tenant),
        ...(submit ? [control('submit', tenant)] : []),
        ...[0, 1, 2, 3].map((i) => logCase(i, tenant)),
      ]) {
        const row = await read(spec.op === 'log' ? ui : backend, spec);
        if (row.error) errors.push(row);
      }
    }
    console.error(mode, reader, 'preflight', errors);
    assert.equal(errors.length, 0);
    await run({ mode, reader, child, ui, backend });
  } finally {
    child.kill();
  }
}

const mode=process.env.MODE
const reverse=process.env.REVERSE==='1'
const now=()=>performance.timeOrigin+performance.now()
async function controls({backend, start, duration, id}){
  const rows=[]
  async function call(at,spec){
    const key=id+'-'+at
    await sleep(Math.max(0,start+at-now()))
    const sent=now()-start
    rows.push({at,sent,id:key,...await read(backend,{...spec,id:key})})
  }
  const jobs=[]
  for(let at=0; at<duration;at+=250){
    const tenant=(at/250)%2?'a':'b'
    if(submit && at%1000===0)jobs.push(call(at+150,control('submit',at%2000?'a':'b')))
    jobs.push(call(at,control('list',tenant,!submit && at%1000>=500)),call(at+100,control('tasks',tenant)))

  }
  await Promise.all(jobs)
  return rows
}

if(process.env.CONTROL_PROC){
  process.on('message',async args=>process.send(await controls(args)))
  process.on('disconnect',()=>process.exit())
  process.send('ready')
}else{
  await benchmark(mode, mode==='multi'?multi:standalone,pathMode)
}

async function run({child,ui,backend}){
  const driver=fork(new URL(import.meta.url),process.argv.slice(2),{
    env:{...process.env,CONTROL_PROC:'1'},stdio:['ignore',2,2,'ipc']})
  try{
    await once(driver,'message',{signal:AbortSignal.timeout(10000)})
    await exec('taskset',['-apc',process.env.CONTROL_CPU,String(driver.pid)])
    await exec('taskset',['-apc',process.env.UI_CPU,String(process.pid)])
    await exec('taskset',['-apc',process.env.UI_CPU,String(child.pid)])
    const sample=async()=>{
      const stats=once(child,'message',{signal:AbortSignal.timeout(5000)})
      child.send('sample')
      const [v]=await stats
      assert.equal(v.deniedReads,0)
      return v
    }
    let seed=reverse?471:179
    const random=()=>((seed=(Math.imul(1664525,seed)+1013904223)>>>0)/4294967296)
    let idx=0
    async function window(split,pattern,duration,n,span=0){
      const start=now()+350
      const id=String(++idx)
      const args={start,duration,backend,id}
      let bg
      if(split){
        bg=once(driver,'message',{signal:AbortSignal.timeout(duration+15000)}).then(([x])=>x)
        driver.send(args)
      }else bg=controls(args)
      const logs=[]
      async function readLog(i,at){
        await sleep(Math.max(0,start+at-now()))
        const sent=now()-start
        const r=await read(ui,logCase(i,i%5===0?'b':'a'))
        logs.push({at,sent,...r})
      }
      const samples=[]
      const monitor=(async()=>{
        for(let t=0;t<duration;t+=5000){
          await sleep(Math.max(0,start+t-now()))
          samples.push({t:now()-start,ui:await sample(),pods:await usage().catch(()=>null)})
        }
      })()
      const jobs=[]
      for(let i=0;i<n;i++){
        const at=pattern==='wave'?1000+i*span/n:i*(duration/n)+(pattern==='random'?random()*200:pattern==='shift'?25:0)
        jobs.push(readLog(i,at))
      }
      await sleep(Math.max(0,start+duration-now()))
      await Promise.all(jobs)
      await monitor
      const rows=await bg
      await sample()
      console.log(JSON.stringify({mode,reader:pathMode,submit,id,start,end:now(),split,pattern,duration,n,span,logs,rows,samples}))
      assert.equal(rows.length,(submit?9:8)*duration/1000)
      assert.equal(logs.length,n)
      assert.deepEqual([...rows,...logs].filter(row=>row.error),[])
    }
    if(submit){
      for(const loaded of reverse?[true,false]:[false,true]){
        await window(true,loaded?'random':'baseline',120000,loaded?600:0)
      }
      return
    }
    await window(true,'warm',10000,50)
    for(const loaded of reverse?[true,false,false,true]:[false,true,true,false]){
      await window(true,loaded?'random':'baseline',48000,loaded?240:0)
    }
    const gates = await verifyReader(ui,backend)
    await sample()
    writeFileSync('evidence/'+pathMode+'/gates.json',JSON.stringify(gates))
  }finally{driver.kill()}
}

async function verifyReader(ui, backend) {
  const results = { mode, reader: pathMode, denied: [], aborts: [], follow: [] };
  for (const tenant of ['a','b']) {
    const other = tenant === 'a' ? 'b' : 'a';
    if (mode === 'multi') {
      for (const i of [0,2]) {
        const response = await fetch(ui + logCase(i, other).path, {
          headers: {'kubeflow-userid': tenant+'@example.test'},
          signal: AbortSignal.timeout(8000), redirect: 'error',
        });
        const body = await response.text();
        assert.equal(response.status,403);
        assert.doesNotMatch(body,/live-[ab]-|past-[ab]-/);
        results.denied.push(response.status);
      }
    }
    for (const i of [1,3]) {
      const spec = logCase(i,tenant);
      const controller = new AbortController();
      const response = await fetch(ui + spec.path, {
        headers: {'kubeflow-userid': tenant+'@example.test','accept-encoding':'identity'},
        signal: AbortSignal.any([controller.signal,AbortSignal.timeout(8000)]),
      });
      assert.equal(response.status,200);
      const stream = response.body.getReader();
      const {value} = await stream.read();
      assert.ok(value.length > 0 && value.length < expected.get(spec.key).length);
      assert.deepEqual(Buffer.from(value),expected.get(spec.key).subarray(0,value.length));
      controller.abort();
      await assert.rejects(stream.read(),{name:'AbortError'});
      const retry = await read(ui,spec);
      assert.equal(retry.error,undefined);
      results.aborts.push({tenant,source:spec.source,retryMs:retry.ms});
    }
  }
  if (pathMode === 'api') {
    const limit = mode === 'multi' ? 4 : 16;
    for (let round=0;round<2;round++) {
      const controller = new AbortController();
      const signal = AbortSignal.any([controller.signal,AbortSignal.timeout(30000)]);
      const first = [];
      const start = now();
      try {
        for (let i=0;i<limit;i++) {
          const sent = now();
          await openFollow(backend,'a','live-pod',signal);
          first.push(now()-sent);
        }
        const filledMs = now()-start;
        await openFollow(backend,'a','live-pod',signal,true);
        if (mode === 'multi') await openFollow(backend,'b','live-pod',signal);
        assert.equal((await read(ui,logCase(0,'b'))).error,undefined);
        results.follow.push({first,filledMs,limit,overload:429});
      } finally {
        controller.abort();
      }
      await sleep(1000);
    }
  }
  return results;
}
