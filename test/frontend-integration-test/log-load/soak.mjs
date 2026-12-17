// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import {fork} from 'node:child_process';
import {once} from 'node:events';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {setTimeout as sleep} from 'node:timers/promises';
import assert from 'node:assert/strict';

const [api, storage, tmp] = process.argv.slice(2);
const expected=JSON.parse(readFileSync(tmp+'/expected.json'));
const child=fork(new URL('./ui.mjs',import.meta.url),[api,storage,tmp,process.env.MODE,'api'],{stdio:['ignore',2,2,'ipc'],execArgv:['--expose-gc'],env:{...process.env,CYCLE_ALLOCATOR:'/tmp/allocator.node'}});
let cycle=0;
const emit=row=>console.log(JSON.stringify({at:Date.now(),cycle,...row}));
let failures=0, active=0;
let timer;
try {
  const [ready]=await once(child,'message',{signal:AbortSignal.timeout(30000)});
  child.on('message',sample=>{
    emit({event:'ui',...sample,active});
    if(sample.deniedReads) failures++;
  });
  timer=setInterval(()=>child.send('sample'),1000);
  async function read(index,key,phase) {
    const tenant=index%2?'a':'b';
    const slow=phase==='load' && index>=8;
    const path='/pipeline/k8s/pod/logs?runid=imported-'+tenant+'&podnamespace=logs-'+tenant+'&podname=log-'+key;
    const row={event:'read',phase,index,key,start:Date.now(),bytes:0};
    const hash=createHash('sha256');
    active++;
    try {
      const res=await fetch('http://127.0.0.1:'+ready.port+path,{headers:{'kubeflow-userid':tenant+'@example.test','accept-encoding':'identity'},signal:AbortSignal.timeout(60000)});
      row.status=res.status;
      for await(const chunk of res.body) {
        row.first??=Date.now()-row.start;
        row.bytes+=chunk.length;
        hash.update(chunk);
        if(slow && res.ok){
          const wait=row.bytes/2048-(Date.now()-row.start-row.first);
          if(wait>0) await sleep(wait);
        }
      }
    }catch(e){row.error=e.cause?.code||e.name}
    active--;
    row.ms=Date.now()-row.start;
    row.digest=hash.digest('hex');
    row.ok=row.status===200 && row.bytes===10485760 && row.digest===expected[tenant].api && !row.error;
    emit(row);
    if(row.status===429 && phase==='load') await sleep(2000);
    else if(!row.ok){failures++;await sleep(500)}
  }
  emit({event:'idle'});
  await sleep(10000);
  for(let i=0;i<12;i++) await read(i,[1,10,100][i%3],'probe');
  for(cycle=1;cycle<=4;cycle++){
  emit({event:'load'});
  const end=Date.now()+60000;
  await Promise.all(Array.from({length:16},async(_,index)=>{
    await sleep(index*60);
    let n=index;
    while(Date.now()<end) await read(index,[1,10,100][n++%3],'load');
  }));
  emit({event:'drained'});
  await sleep(60000);
  emit({event:'rested'});
  }
  clearInterval(timer);
  await sleep(1000);
  for(const command of ['before','gc','gc','collected','trim','trimmed']){
    const response=once(child,'message',{signal:AbortSignal.timeout(10000)});
    child.send(command);
    assert.equal((await response)[0].command,command);
    await sleep(1500);
  }
  for(let i=0;i<6;i++) await read(i,[1,10,100][i%3],'recover');
  emit({event:'end',failures});
  assert.equal(failures,0);
}finally{
  clearInterval(timer);
  child.kill();
}
