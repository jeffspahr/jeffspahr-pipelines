from pathlib import Path
import csv,statistics as st,math,json
root=Path(__file__).parent
def p95(xs):
    return sorted(xs)[math.ceil(.95*len(xs))-1]
records=[]
gates=[]
snap=set()
schedules={}
for p in sorted((root/'raw').glob('readers-*/*')):
    if not p.is_dir():continue
    _,mode,a,b=p.parent.name.split('-')
    assert (p/'before.txt').read_bytes()==(p/'after.txt').read_bytes()
    snap.add((p/'before.txt').read_text())
    windows=list(map(json.loads,(p/'0.jsonl').read_text().splitlines()))
    assert len(windows)==7
    g=json.loads((p/'gates.json').read_text())
    assert len(g['aborts'])==4 and g['denied']==[403]*(4 if mode=='multi' else 0)
    assert len(g['follow'])==(2 if p.name=='api' else 0)
    gates.append(g)
    for t in windows:
        assert t['reader']==p.name and t['mode']==mode
        assert len(t['rows'])==(9 if t['submit'] else 8)*t['duration']//1000
        assert len(t['logs'])==t['n']
        assert all(x['status']==200 and not x.get('error') for x in t['rows']+t['logs'])
        key=mode,a,b,t['id'],t['submit']
        schedule=sorted((x['tenant'],x['pod'],x['source'],x['at']) for x in t['logs'])
        assert schedules.setdefault(key,schedule)==schedule
    for writes in [False,True]:
        selected=[t for t in windows if t['submit']==writes and t['pattern']!='warm']
        logs=[x for t in selected for x in t['logs']]
        assert len(logs)==(300 if writes else 480)
        r=dict(mode=mode,host=a+b,reader=p.name,writes=writes)
        for source in ['all','live','past']:
            for pod in ['both','live-pod','init-driver']:
                xs=[x for x in logs if (source=='all' or x['source']==source) and (pod=='both' or x['pod']==pod)]
                for k in ['first','ms']:
                    r[source+'_'+pod+'_'+k]=p95([x[k] for x in xs])
        for op in (['list','tasks','submit'] if writes else ['list','small','wide','tasks']):
            for phase in ['baseline','random']:
                xs=[x for t in selected if t['pattern']==phase for x in t['rows'] if (x['op']==op or (x['op']=='list' and op==('wide' if x['at']%1000>=500 else 'small')))]
                r[op+'_'+phase]=p95([x['ms'] for x in xs])
            r[op+'_change']=100*(r[op+'_random']/r[op+'_baseline']-1)
        records.append(r)
assert len(snap)==1 and '516' in next(iter(snap)) and '1548' in next(iter(snap))
assert len(records)==32
with (root/'hosts.csv').open('w') as f:
    w=csv.DictWriter(f,fieldnames=list(dict.fromkeys(k for r in records for k in r)))
    w.writeheader()
    w.writerows(records)
for mode in ['standalone','multi']:
    rounds=[x for g in gates if g['mode']==mode for x in g['follow']]
    print(mode,'follow',sum(len(r['first']) for r in rounds),p95([v for r in rounds for v in r['first']]),max(r['filledMs'] for r in rounds[1::2]))
    for writes in [False,True]:
        print(mode,'writes',writes)
        def vals(reader,k):
            return [r[k] for r in records if (r['mode'],r['writes'],r['reader'])==(mode,writes,reader)]
        for k in list(next(r for r in records if r['writes']==writes))[4:]:
            x,y=vals('direct',k),vals('api',k)
            print(k,round(st.mean(x),3),round(st.mean(y),3),round(100*(st.mean(y)/st.mean(x)-1),1) if 'change' not in k else '-',sum(j>i for i,j in zip(x,y)),sum(j>=10 for j in y) if 'change' in k else '')
