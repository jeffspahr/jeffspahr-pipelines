from pathlib import Path
from collections import Counter,defaultdict
from statistics import mean,median
import csv,math,json,hashlib
root=Path(__file__).parent
samples=defaultdict(list)
def p95(x):return sorted(x)[math.ceil(len(x)*.95)-1]
expected={}
for p in sorted((root/'raw').glob('large-*')):
    _,mode,rep,order=p.name.split('-')
    data=[json.loads(l) for l in (p/'results.jsonl').read_text().splitlines()]
    print(p.name,len(data),Counter((x['source'],x['size'],x['reader'],x.get('status'),x.get('error'),x['bytes']) for x in data if not x['ok']).most_common(6))
    assert len(data)==252 and all(x['ok'] for x in data)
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
assert len(samples)==96
hosts=[]
for (mode,src,size,reader,host),xs in samples.items():
    assert sorted(x['round'] for x in xs)==list(range(1,21))
    assert len(Counter((x['tenant'],x['position']) for x in xs))==4
    hosts.append(dict(mode=mode,source=src,size=size,reader=reader,host=host,first=p95([x['first'] for x in xs]),median=median(x['ms'] for x in xs),full=p95([x['ms'] for x in xs]),maximum=max(x['ms'] for x in xs),over30=sum(x['ms']>=30000 for x in xs)))
with (root/'hosts.csv').open('w') as f:
    w=csv.DictWriter(f,fieldnames=hosts[0]);w.writeheader();w.writerows(hosts)
print('mode source size first direct/api, median direct/api, full p95 direct/api, ratio, hosts slower, max direct/api, >=30s')
for mode in ['standalone','multi']:
 for src in ['live','past']:
  for size in [1,10,100]:
    def get(reader,k):
        return [r[k] for r in hosts if (r['mode'],r['source'],r['size'],r['reader'])==(mode,src,size,reader)]
    a,b=[get(reader,'full') for reader in ['direct','api']]
    print(mode,src,size,*[round(mean(get(r,k)),2) for k in ['first','median','full'] for r in ['direct','api']],round(mean(b)/mean(a),2),sum(y>x for x,y in zip(a,b)),*[round(max(get(r,'maximum')),2) for r in ['direct','api']],sum(sum(get(r,'over30')) for r in ['direct','api']))
