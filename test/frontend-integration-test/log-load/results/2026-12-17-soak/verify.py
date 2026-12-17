# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Check raw benchmark artifacts or the archived evidence and summarize each run."""
import gzip
import json
import sys
from math import ceil
from pathlib import Path
from statistics import median

base = Path(sys.argv[1]) if len(sys.argv) > 1 else Path('raw')
expected = json.loads(Path('expected.json').read_text())
mib = 1024**2


def lines(path):
    if path.exists():
        return path.read_text().splitlines()
    with gzip.open(str(path)+'.gz', 'rt') as stream:
        return stream.read().splitlines()


def percentile(data, q):
    return sorted(data)[ceil(len(data)*q/100)-1]


def report(root):
    _, mode, variant, delay = root.name.split('-')
    folder = root/'paired'
    assert lines(folder/'restarts.txt')[0].split() == ['0', '0']
    assert lines(folder/'before.txt') == lines(folder/'after.txt')
    rows = [json.loads(line) for line in lines(root/'results.jsonl')]
    phases = {r['event']:r['at'] for r in rows if r['event'] not in ('ui','read')}
    assert rows[-1]['event'] == 'end' and rows[-1]['failures'] == 0
    start, drained = phases['load'], phases['drained']
    assert 300000 <= drained-start < 370000
    reads = [r for r in rows if r['event']=='read']
    ui = [r for r in rows if r['event']=='ui']
    assert all(r['deniedReads']==0 for r in ui)
    assert all(r['active']==0 for r in ui if drained < r['at'] < drained+89000)
    for r in reads:
        if r.get('status') == 429:
            assert r['phase']=='load' and 'error' not in r
            continue
        assert r['ok'] and r['status']==200 and r['bytes']==10*mib, r
        assert r['digest']==expected['a' if r['index']%2 else 'b']['api']
    success = [r for r in reads if r['ok']]
    load = [r for r in success if r['phase']=='load']
    assert {r['index'] for r in load}==set(range(16))
    assert len(success)==len(load)+18
    assert sum(r['phase']=='recover' for r in success)==6
    api, opens, copies = [], [], []
    for line in lines(folder/'api.txt'):
        name, *fields = line.split()
        if name=='memory':
            api.append(dict(zip(('at','rss','heap','inuse','gc','goroutines'),map(int,fields))))
        elif name=='storeOpen':
            opens.append(tuple(map(int,fields)))
        elif name=='fixtureReader':
            assert fields[2:]==['false']*3
            copies.append(tuple(map(int,fields[:2])))
    relays = [tuple(map(int,line.split()[1:])) for line in lines(folder/'relay.txt')]
    gets = [r for r in relays if r[0]>=phases['idle']]
    assert len(opens)==len(copies)==len(success), (len(opens),len(copies),len(success))
    assert len(gets)>=len(opens)
    assert all(t[1]>=int(delay) for t in gets)
    if int(delay):
        assert all(t[1]>=int(delay) for t in opens)
    summary = dict(mode=mode,variant=variant,delay=int(delay),completed=len(load),
                   rejected=len(reads)-len(success),slow_count=sum(r['index']>=8 for r in load),
                   relay_wait=median(t[1] for t in gets),get_count=len(gets),
                   open_ms=median(t[1] for t in opens))
    assert len(gets) == len(success)
    assert len([r for r in reads if r['phase']=='probe'])==12
    assert sorted(phases)==['drained','end','idle','load']
    summary['probe_open_ms']=median(ms for t,ms in opens if t<start)
    summary['load_open_ms']=median(ms for t,ms in opens if start<=t<drained)
    summary['load_ttfb_p95']=percentile([r['first'] for r in load if r['index']<8],95)
    summary['reader_seconds_per_second']=round(sum(b-a for a,b in copies if start<=a<drained)/(drained-start),2)
    for key, group in [('fast',[r for r in load if r['index']<8]),
                       ('slow',[r for r in load if r['index']>=8]),
                       ('raw',[r for r in reads if r['phase']=='probe' and r['key']==1]),
                       ('compressed',[r for r in reads if r['phase']=='probe' and r['key']!=1])]:
        summary[key] = [round(median(r['first'] for r in group),1),
                        round(median(r['ms'] for r in group),1),
                        percentile([r['ms'] for r in group],95)]
    for name, records, metrics in [('api',api,['rss','heap','inuse','goroutines']),
                                   ('ui',ui,['rss','heapUsed','external','active'])]:
        initial=[r for r in records if phases['idle']<=r['at']<phases['idle']+9500]
        active=[r for r in records if start<=r['at']<start+300000]
        idle=[r for r in records if drained+60000<=r['at']<drained+89000]
        assert len(initial)>=7 and len(active)>=280 and len(idle)>=24
        for field in metrics:
            def value(rs, agg=median):
                factor = 1 if field in ('active','goroutines') else mib
                return round(agg(r[field] for r in rs)/factor,1)
            minutes = [value([r for r in active if (r['at']-start)//60000==i]) for i in range(5)]
            summary[name+'_'+field] = [value(initial),*minutes,value(active,max),value(idle)]
    return summary


roots = sorted(base.glob('profile-*'))
for root in roots:
    print(json.dumps(report(root)),flush=True)
assert len(roots)==8
