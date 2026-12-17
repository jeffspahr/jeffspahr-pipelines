# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Run in the evidence directory. Optional argument: extracted workflow artifacts."""
import gzip
import json
import sys
from math import ceil
from pathlib import Path
from statistics import median

base = Path(sys.argv[1]) if len(sys.argv)>1 else Path('raw')
expected = json.loads(Path('expected.json').read_text())
MIB = 2**20


def lines(p):
    if p.exists():
        return p.read_text().splitlines()
    return gzip.decompress(Path(str(p)+'.gz').read_bytes()).decode().splitlines()


def stats(values, unit=1):
    v=sorted(values)
    return [round(median(v)/unit, 3), round(v[ceil(.95*len(v))-1]/unit, 3)]


def memory(samples):
    assert len({s['pid'] for s in samples})==1
    fields=['rss','heapUsed','external','arrayBuffers','allocated','free','mapped','connections','handles','active']
    return {k:round(median((s | s['native'])[k] for s in samples)/(1 if k in fields[-3:] else MIB),2)
            for k in fields}


def report(root):
    _, mode, rate, replica = root.name.split('-')
    folder=root/'paired'
    assert lines(folder/'restarts.txt')[0].split()==['0','0']
    assert lines(folder/'before.txt')==lines(folder/'after.txt')
    rows=list(map(json.loads,lines(root/'results.jsonl')))
    assert rows[-1]['event']=='end' and rows[-1]['failures']==0
    ui=[r for r in rows if r['event']=='ui']
    assert len({s['pid'] for s in ui})==1
    assert all(s['deniedReads']==0 for s in ui)
    reads=[r for r in rows if r['event']=='read']
    for r in reads:
        if r.get('status')==429:
            assert r['phase']=='load' and 'error' not in r
            continue
        assert r['ok'] and r['status']==200 and r['bytes']==10*MIB
        assert r['digest']==expected['a' if r['index']%2 else 'b']['api']
    success=[r for r in reads if r['ok']]
    assert sum(r['phase']=='probe' for r in success)==12
    assert sum(r['phase']=='recover' for r in success)==6
    api, reviews, opens, closes=[],[],[],[]
    for line in lines(folder/'api.txt'):
        tag,*v=line.split()
        if tag=='memory':
            api.append(tuple(map(int,v)))
        elif tag=='storeOpen':
            opens.append(tuple(map(int,v)))
        elif tag=='fixtureReader':
            assert v[2:]==['false']*3
            closes.append(int(v[1]))
        elif tag=='review':
            assert v[-2:]==['1',rate], v
            reviews.append(tuple(map(int,v)))
        else:
            raise ValueError(tag)
    assert len(opens)==len(closes)==len(success)
    assert len(lines(folder/'relay.txt'))==len(opens)
    # Admission and scope lookup can reject before review. The second
    # lookup and namespace admission can reject after review.
    if mode=='multi':
        assert len(success)<=len(reviews)<=len(reads)
    else:
        assert not reviews
    result=dict(mode=mode,rate=int(rate),replica=int(replica),verified=len(success),
                rejected=len(reads)-len(success),reviews=len(reviews),cycles=[])
    result['cold']=memory([s for s in ui if s['cycle']==0][:8])
    for cycle in range(1,5):
        t={r['event']:r['at'] for r in rows if r['cycle']==cycle and r['event'] in ('load','drained','rested')}
        start,drain,rest=t['load'],t['drained'],t['rested']
        assert 60000<=drain-start<125000 and 59999<=rest-drain<65000
        active=[s for s in ui if start+10000<=s['at']<start+60000]
        idle=[s for s in ui if rest-15000<=s['at']<rest]
        assert len(active)>=43 and len(idle)>=12
        assert all(not s['active'] for s in idle)
        trial=[r for r in success if r['cycle']==cycle]
        assert {r['index'] for r in trial}==set(range(16))
        # Omit initial burst tokens and end-of-cycle drain from rate and latency.
        def steady(t):
            return start+10000<=t<start+60000
        fast=[r for r in trial if r['index']<8 and steady(r['start'])]
        c=dict(reads=len(trial),rps=sum(steady(r['at']) for r in trial)/50,
               first=stats([r['first'] for r in fast]),completion=stats([r['ms'] for r in fast]),
               load=memory(active),idle=memory(idle),
               peak_rss=round(max(s['rss'] for s in ui if start<=s['at']<drain)/MIB,2))
        if reviews:
            count=sum(start<=r[0]<=drain for r in reviews)
            attempts=sum(r['cycle']==cycle for r in reads)
            assert len(trial)<=count<=attempts
            c['post_review_rejections']=count-len(trial)
            c['pre_review_rejections']=attempts-count
            subset=[r for r in reviews if steady(r[0])]
            assert subset and all(r[3]>=r[4] for r in subset)
            for i,name in enumerate(['identity','scope','review','wait','transport'],1):
                c[name]=stats([r[i] for r in subset],1000)
            c['review_residual']=stats([r[3]-r[4] for r in subset],1000)
        c['api_rss']=stats([r[1] for r in api if steady(r[0])],MIB)
        result['cycles'].append(c)
    assert sum(c['reads'] for c in result['cycles'])+18==len(success)
    for name in ['before','collected','trimmed']:
        result[name]=memory([s for s in ui if s['command']==name])
    return result


if __name__=='__main__':
    roots=sorted(base.glob('profile-*'))
    for root in roots:
        print(json.dumps(report(root)),flush=True)
    assert len(roots)==10
