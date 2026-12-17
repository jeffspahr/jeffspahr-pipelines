from pathlib import Path
from collections import Counter,defaultdict
from statistics import mean,median
import csv,math,json,hashlib
root=Path(__file__).parent
samples=defaultdict(list)
def p95(x):return sorted(x)[math.ceil(len(x)*.95)-1]
expected={}
for p in sorted((root/'raw').glob('profile-*')):
    _,mode,rep,order=p.name.split('-')
    data=[json.loads(l) for l in (p/'results.jsonl').read_text().splitlines()]
    print(p.name,len(data),Counter((x['source'],x['size'],x['reader'],x.get('status'),x.get('error'),x['bytes']) for x in data if not x['ok']).most_common(6))
    assert len(data)==504 and all(x['ok'] for x in data)
    assert (p/'paired/before.txt').read_bytes()==(p/'paired/after.txt').read_bytes()
    for x in data:
        k=(x['source'],x['tenant'],x['size'])
        if k not in expected:
            h=hashlib.sha256()
            for i in range(x['size']*2048):
                h.update(('%-511s\n'%('-'.join(map(str,k))+'-'+str(i))).encode())
            expected[k]=h.hexdigest()
        assert x['digest']==expected[k] and x['bytes']==x['size']*1048576 and x['status']==200
        if x['round']:samples[(mode,x['source'],x['size'],x['reader'],rep+order)].append(x)
assert len(samples)==192
hosts=[]
for (mode,src,size,reader,host),xs in samples.items():
    assert sorted(x['round'] for x in xs)==list(range(1,21))
    assert Counter(x['tenant'] for x in xs)=={'a':10,'b':10}
    hosts.append(dict(mode=mode,source=src,size=size,reader=reader,host=host,first=p95([x['first'] for x in xs]),median=median(x['ms'] for x in xs),full=p95([x['ms'] for x in xs]),maximum=max(x['ms'] for x in xs),over30=sum(x['ms']>=30000 for x in xs)))
with (root/'hosts.csv').open('w') as f:
    w=csv.DictWriter(f,fieldnames=hosts[0],lineterminator='\n');w.writeheader();w.writerows(hosts)
print('Each series gives direct, API baseline, buffered, fast, both. Live only gives direct, API baseline and both.')
for mode in ['standalone','multi']:
 for src in ['live','past']:
  readers=['direct','api','buffered','fast','both'] if src=='past' else ['direct','api','both']
  for size in [1,10,100]:
   def get(reader,k):
    v=[r[k] for r in hosts if (r['mode'],r['source'],r['size'],r['reader'])==(mode,src,size,reader)]
    assert len(v)==4
    return v
   print(mode,src,size,*[[round(mean(get(r,k)),2) for r in readers] for k in ('first','full')])
   if src=='past':
    for r in ['api','buffered','fast','direct']:
     print('    both vs',r,'p95 change %',round(100*(mean(get('both','full'))/mean(get(r,'full'))-1),1),'wins',sum(x<y for x,y in zip(get('both','full'),get(r,'full'))))
print('worst',max(r['maximum'] for r in hosts),'over30',sum(r['over30'] for r in hosts))
for stem in ['Parse-baseline','Parse-fast','HTTP-baseline','HTTP-buffered']:
    ns=[];alloc=[]
    for p in (root/'raw').glob('profile-*/'+stem+'.txt'):
        for line in p.read_text().splitlines():
            if 'ns/op' in line:
                fields=line.split()
                ns.append(float(fields[fields.index('ns/op')-1]))
                alloc.append(int(fields[fields.index('allocs/op')-1]))
    assert len(ns)==24
    print(stem,'median ms/MiB',round(median(ns)/1e6,4),'allocations',median(alloc))
