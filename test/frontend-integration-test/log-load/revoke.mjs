// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import { execFileSync } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';
const base = 'http://' + process.argv[2] + ':8888/apis/v2/runs/';
const now = () => performance.now();
const log = record => console.log(JSON.stringify(record));
const command = (...args) => execFileSync('kubectl',['-n','logs-a',...args]);
const ctl = new AbortController();
const signal = AbortSignal.any([ctl.signal, AbortSignal.timeout(65000)]);
const request = (tenant,pod,follow=true) => fetch(base+'run-'+tenant+'/nodes/'+pod+'/log?follow='+follow,{
  headers:{'kubeflow-userid':tenant+'@example.test'},signal,redirect:'error'
});
async function stream(tenant,pod) {
  const res = await request(tenant,pod);
  assert.equal(res.status,200);
  const reader=res.body.getReader();
  const first=await reader.read();
  assert.match(Buffer.from(first.value).toString(),new RegExp('^live-'+tenant+'-'+pod));
  const state={tenant,pod,reads:1,last:now()};
  state.done=(async()=>{
    try {
      while(!(await reader.read()).done) {
        state.reads++;
        state.last=now();
      }
      state.ended='eof';
    } catch(err) {
      state.ended=err.name;
    }
    state.end=now();
  })();
  return state;
}
async function finite(expected) {
  for(let i=0;i<20;i++) {
    const res=await request('a','live-pod',false);
    await res.body.cancel();
    if(res.status===expected)return;
    await sleep(200);
  }
  assert.fail('missing expected finite status '+expected);
}
try {
  const idle=await stream('a','live-pod');
  const active=await stream('a','init-driver');
  const other=await stream('b','init-driver');
  await sleep(16500);
  for(const s of [idle,active,other]) assert(!s.end);
  assert(active.reads>3 && other.reads>3);
  log({authorizedAfterMs:16500,idle:idle.reads,active:active.reads,other:other.reads});
  const before=now();
  command('delete','rolebinding','reader');
  await finite(403);
  const denied=now();
  const otherAtDenial=other.reads;
  await sleep(17000);
  for(const s of [idle,active])log({source:s.pod,fresh:403,ended:s.ended||null,afterRemovalMs:s.end?s.end-before:null,afterDenialMs:s.end?s.end-denied:null,lastChunkAfterDenialMs:s.last-denied});
  log({otherContinued:other.reads-otherAtDenial,otherEnded:!!other.end});
  assert(!other.end && other.reads>otherAtDenial);
  assert([active,idle].every(s=>s.end && s.end-before<=15000 && s.ended!=='eof'),'old streams failed to abort within 15s');
  command('create','rolebinding','reader','--role=reader','--user=a@example.test');
  await finite(200);
  for(let i=0;i<4;i++)await stream('a','live-pod');
  const excess=await request('a','live-pod');
  assert.equal(excess.status,429);
  assert.equal(excess.headers.get('retry-after'),'2');
  await excess.body.cancel();
  log({refilled:4,excess:429,retrySeconds:2});
} finally {
  ctl.abort();
}
