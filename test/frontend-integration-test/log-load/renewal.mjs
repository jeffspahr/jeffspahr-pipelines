// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import { openFollow } from './gates.mjs';
import { execFileSync } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';
const api='http://'+process.argv[2]+':8888';
const ctl=new AbortController();
try {
  const stream=await openFollow(api,'a','live-pod',AbortSignal.any([ctl.signal,AbortSignal.timeout(45000)]));
  let ended;
  const consume=(async()=>{
    try{while(!(await stream.read()).done){}}
    catch(e){if(!ctl.signal.aborted) console.error('stream terminated',e.name)}
    ended=performance.now();
  })();
  // Remove only the disposable fixture user's read binding, after all measurements.
  execFileSync('kubectl',['-n','logs-a','delete','rolebinding','reader']);
  let status;
  for(let i=0;i<15;i++){
    const res=await fetch(api+'/apis/v2/runs/run-a/nodes/live-pod/log',{headers:{'kubeflow-userid':'a@example.test'},signal:AbortSignal.timeout(4000)});
    status=res.status;
    await res.body.cancel();
    if(status===403)break;
    await sleep(250)
  }
  assert.equal(status,403);
  const denied=performance.now();
  await sleep(20000);
  console.log(JSON.stringify({newRequest:status,elapsed:performance.now()-denied,existingEnded:!!ended,msAfterDenial:ended==null?null:ended-denied}));
  ctl.abort();
  await consume;
}finally{ctl.abort()}
