// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import { fork } from 'node:child_process';
import { once } from 'node:events';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';

const [standalone,multi,storage,tmp,both,structured] = process.argv.slice(2);
const mode = process.env.MODE;
const api = mode === 'multi' ? multi : standalone;
const readers = new Map();
const expected = JSON.parse(readFileSync(tmp+'/expected.json'));
async function measure(reader,size,kind,round,index) {
  const {url} = readers.get(reader);
  const tenant=index%2?'a':'b';
  const path = '/pipeline/k8s/pod/logs?runid=imported-'+tenant+'&podnamespace=logs-'+tenant+'&podname=log-'+size;
  const hash = createHash('sha256');
  const row = {mode,reader,size,kind,round,index,tenant,start:Date.now(),bytes:0};
  const controller=new AbortController();
  const start=performance.now();
  const bytes=reader==='direct'?expected[tenant].size:10*1048576;
  try {
    const res=await fetch(url+path,{headers:{'kubeflow-userid':tenant+'@example.test','accept-encoding':'identity'},
      redirect:'error',signal:AbortSignal.any([controller.signal,AbortSignal.timeout(60000)])});
    row.status=res.status;
    for await(const chunk of res.body){
      row.first ??= performance.now()-start;
      row.bytes+=chunk.length;
      hash.update(chunk);
      if(kind==='cancel' && row.bytes>=65536){
        await sleep(150);
        row.abort=Date.now();
        controller.abort();
        break;
      }
      if(kind==='slow') await sleep(Math.max(1,row.bytes/4096-(performance.now()-start-row.first)));
    }
  } catch(e) {
    // Async iterator cleanup can throw after our own abort.
    if (kind==='cancel' && row.abort && controller.signal.aborted && e.name==='AbortError') {
      row.clientAbort=true;
    } else {
      row.error=e.cause?.code||e.name;
    }
  }
  row.ms=performance.now()-start;
  row.digest=hash.digest('hex');
  row.ok=row.status===200 && !row.error && (kind==='cancel'?!!row.abort && row.bytes<bytes:
    row.bytes===bytes && row.digest===expected[tenant][reader==='direct'?'direct':'api']);
  console.log(JSON.stringify(row));
  return row.ok;
}
try {
  for(const [reader,address] of Object.entries({direct:api,api,both,structured})) {
    const child=fork(new URL('./ui.mjs',import.meta.url),[address,storage,tmp,mode,reader==='direct'?'direct':'api'],{stdio:['ignore',2,2,'ipc']});
    readers.set(reader,{child});
    const [ready]=await once(child,'message',{signal:AbortSignal.timeout(30000)});
    readers.get(reader).url='http://127.0.0.1:'+ready.port;
  }
  let failures=0;
  for(let round=0;round<2;round++){
    const paths=['direct','api','both','structured'];
    if((round+Number(process.env.API_FIRST))%2) paths.reverse();
    for(const reader of paths){
      for(const [size,kinds] of [[1,['full','full','full','full']],[10,['full','full','full','full']],
        [100,['full','full','full','full']],[100,['slow','slow','cancel','cancel','full','full']],
        [10,['recovery','recovery']]]){
        const results=await Promise.all(kinds.map((kind,i)=>measure(reader,size,kind,round,i)));
        failures+=results.filter(ok=>!ok).length;
        await sleep(250);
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
