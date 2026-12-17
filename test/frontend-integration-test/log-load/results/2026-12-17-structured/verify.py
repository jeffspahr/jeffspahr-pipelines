# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Run with python3 verify.py inside the evidence directory."""
import hashlib
import json
import subprocess
import sys
import tempfile
from collections import Counter, defaultdict
from pathlib import Path
from statistics import median

expected = json.loads(Path('expected.json').read_text())
# Recreate the first 256 KiB independently from the received data.
prefixes = {}
with tempfile.TemporaryDirectory() as tmp:
    subprocess.run([sys.executable, '../../structured.py', tmp], check=True)
    for tenant in 'ab':
        raw = (Path(tmp) / (tenant+'-1')).read_bytes()[:512*1024]
        prefixes[tenant, True] = raw
        api = []
        for i, line in enumerate(raw.splitlines()[:512]):
            if i % 5 == 0:
                line = json.loads(line)['log'].encode()
            elif i % 5 == 1:
                line = line.split(b' ', 3)[3]
            elif i % 5 == 2:
                line = line.split(b' ', 1)[1]
            api.append(line + b'\n')
        prefixes[tenant, False] = b''.join(api)
samples = defaultdict(list)
counts = Counter()
files = sorted(Path('.').glob('profile-*/results.jsonl'))
assert len(files) == 4
for path in files:
    rows = [json.loads(line) for line in path.read_text().splitlines()]
    assert len(rows) == 160
    for r in rows:
        reader, kind, size = r['reader'], r['kind'], r['size']
        assert r['status'] == 200 and r['ok'] and 'error' not in r, r
        counts[kind] += 1
        ref = expected[r['tenant']]
        if kind == 'cancel':
            prefix = prefixes[r['tenant'], reader=='direct']
            assert r['abort'] and 65536 <= r['bytes'] <= len(prefix)
            assert r['digest'] == hashlib.sha256(prefix[:r['bytes']]).hexdigest()
        else:
            assert r['digest'] == ref['direct' if reader == 'direct' else 'api']
            assert r['bytes'] == (ref['size'] if reader == 'direct' else 10485760)
        if kind == 'full' and r['index'] >= 4:
            kind = 'alongside'
        samples[(r['mode'], kind, size, reader)].append(r['ms'])
    for reader, variant in [('api', 'main'), ('both', 'both'), ('structured', 'structured')]:
        events = (path.parent / 'paired' / (variant+'.txt')).read_text().splitlines()
        assert len(events) == 40, (path, reader, len(events))
        copies = []
        for line in events:
            _, opened, closed, canceled, failed, close_error = line.split()
            assert close_error == 'false' and canceled == failed
            copies.append((int(opened), int(closed), canceled == 'true'))
        copies.sort()
        # The workload serializes waves. API records have no request IDs.
        # Count observed cancellations separately from finished copies.
        for trial in range(2):
            group = copies[trial*20:trial*20+20]
            assert not any(err for _, _, err in group[:12]+group[18:])
            wave = group[12:18]
            cuts = sorted(r['abort'] for r in rows if r['reader']==reader
                          and r['kind']=='cancel' and r['round']==trial)
            assert len(cuts)==2
            canceled = [close for _,close,err in wave if err]
            assert len(canceled)<=2 and all(t>=cuts[0] for t in canceled)
            assert sum(close<=cuts[-1] and not err for _,close,err in wave)>=2-len(canceled)
            print(path.parent, reader, trial, 'canceled', len(canceled),
                  'closed before first abort',sum(close<cuts[0] for _,close,_ in wave),
                  'last canceled close minus last abort (ms)',
                  max(canceled)-cuts[-1] if canceled else None)
print(counts)
assert counts == dict(full=448, slow=64, cancel=64, recovery=64)
for key, values in sorted(samples.items()):
    print(*key, len(values), round(median(values),1), round(max(values),1))
