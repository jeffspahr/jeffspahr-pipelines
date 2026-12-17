# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
import gzip
import hashlib
import json
import pathlib
import sys
import tarfile

root = pathlib.Path(sys.argv[1])
stamp = '2026-12-10T00:00:00Z'
manifest = {}
for tenant in 'ab':
    raw = root / f'{tenant}-1'
    api = hashlib.sha256()
    direct = hashlib.sha256()
    with raw.open('wb') as out:
        for i in range(20480):
            msg = f'{tenant}-{i}-café-'.encode().ljust(511, b'x').decode()
            if i % 5 == 0:
                record = json.dumps(dict(log=msg, timestamp=stamp))
            elif i % 5 == 1:
                record = stamp + ' stderr F ' + msg
            elif i % 5 == 2:
                record = stamp + ' ' + msg
            elif i % 5 == 3:
                record = msg = ('{"msg":"stdout F ' + tenant + str(i)).ljust(509,'y') + '"}'
            else:
                record = msg
            data = (record + '\n').encode()
            out.write(data)
            direct.update(data)
            api.update((msg + '\n').encode())
    (root / f'{tenant}-10').write_bytes(gzip.compress(raw.read_bytes()))
    with tarfile.open(root / f'{tenant}-100', 'w:gz', format=tarfile.USTAR_FORMAT) as tar:
        tar.add(raw, arcname='main.log')
    manifest[tenant] = dict(api=api.hexdigest(), direct=direct.hexdigest(), size=raw.stat().st_size)
(root / 'expected.json').write_text(json.dumps(manifest))
