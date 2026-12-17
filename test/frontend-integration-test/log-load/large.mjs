// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import { fork } from 'node:child_process';
import { once } from 'node:events';
import { createHash } from 'node:crypto';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';

const [standalone,multi,storage,tmp,buffered,fast,both] = process.argv.slice(2);
const mode = process.env.MODE;
const api = mode === 'multi' ? multi : standalone;
const readers = new Map();
const expected = new Map();
function digest(source,tenant,size) {
  const prefix = [source,tenant,size].join('-')+'-';
  if (!expected.has(prefix)) {
    const hash = createHash('sha256');
    for(let i=0;i<size*2048;i++) hash.update((prefix+i).padEnd(511)+'\n');
    expected.set(prefix,hash.digest('hex'));
  }
  return expected.get(prefix);
}
async function measure(reader,source,tenant,size,round,position) {
  const {url} = readers.get(reader);
  const run = (source==='live'?'run-':'imported-')+tenant;
  const path = '/pipeline/k8s/pod/logs?runid='+run+'&podnamespace=logs-'+tenant+'&podname=log-'+size;
  const sha = digest(source,tenant,size);
  const hash = createHash('sha256');
  const row = {mode,reader,source,tenant,size,round,position,bytes:0,chunks:0};
  const start = performance.now();
  try {
    const res = await fetch(url+path,{headers:{'kubeflow-userid':tenant+'@example.test','accept-encoding':'identity'},
      redirect:'error',signal:AbortSignal.timeout(60000)});
    row.status=res.status;
    for await(const chunk of res.body) {
      row.first ??= performance.now()-start;
      row.bytes+=chunk.length;
      row.chunks++;
      hash.update(chunk);
    }
  } catch (e) {
    row.error=e.cause?.code || e.name;
  }
  row.ms=performance.now()-start;
  row.digest=hash.digest('hex');
  row.ok=row.status===200 && row.bytes===size*1048576 && row.digest===sha && !row.error;
  console.log(JSON.stringify(row));
  await sleep(150);
  return row.ok;
}
try {
  for(const [reader,address] of Object.entries({direct:api,api,buffered,fast,both})) {
    const child = fork(new URL('./ui.mjs',import.meta.url),[address,storage,tmp,mode,reader==='direct'?'direct':'api'],{stdio:['ignore',2,2,'ipc']});
    readers.set(reader,{child});
    const [ready]=await once(child,'message',{signal:AbortSignal.timeout(30000)});
    readers.get(reader).url='http://127.0.0.1:'+ready.port;
  }
  const cases = [1,10,100].flatMap(size=>['live','past'].map(source=>({size,source})));
  if(process.env.REVERSE==='1') cases.reverse();
  let failures=0;
  for(let round=0;round<=20;round++) {
    for(let j=0;j<cases.length;j++) {
      const {size,source}=cases[(j+round)%cases.length];
      const tenant=round%2?'b':'a';
      // Rotate first position across paired runs and alternate direction.
      const paths = source==='live' ? ['direct','api','both'] : ['direct','api','buffered','fast','both'];
      const offset = (round+j)%paths.length;
      const order = paths.slice(offset).concat(paths.slice(0,offset));
      if((Math.floor((round-1)/2)+Number(process.env.API_FIRST))%2) order.reverse();
      for(const [position,reader] of order.entries()) {
        if(!await measure(reader,source,tenant,size,round,position)) failures++;
      }
    }
  }
  for(const {child} of readers.values()){
    const stats=once(child,'message',{signal:AbortSignal.timeout(5000)});
    child.send('sample');
    assert.equal((await stats)[0].deniedReads,0);
  }
  assert.equal(failures,0);
} finally {
  for(const {child} of readers.values()) child.kill();
}
