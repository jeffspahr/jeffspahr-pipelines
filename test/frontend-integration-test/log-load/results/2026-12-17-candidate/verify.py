# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Validate candidate observations. Run inside this folder with Python 3."""

import csv
import gzip
import json
import math
from collections import Counter, defaultdict
from pathlib import Path
from statistics import mean


def text(path):
    return gzip.decompress(Path(str(path) + '.gz').read_bytes()).decode()


def read(path):
    return [json.loads(line) for line in text(path).splitlines()]


def p95(values):
    return sorted(values)[math.ceil(0.95 * len(values)) - 1]


def table(name, rows):
    with open(name + '.csv', 'w') as out:
        w = csv.DictWriter(
            out,
            lineterminator='\n',
            fieldnames=list(dict.fromkeys(k for row in rows for k in row)),
        )
        w.writeheader()
        for row in rows:
            w.writerow(
                {
                    k: round(v, 4) if isinstance(v, float) else v
                    for k, v in row.items()
                }
            )


def summarize_resources(windows, mode):
    peaks = []
    for w in windows:
        pending = 0
        for _, delta in sorted(
            [(r['sent'], 1) for r in w['logs']]
            + [(r['sent'] + r['ms'], -1) for r in w['logs']]
        ):
            pending += delta
            peaks.append(pending)
    samples = [s for w in windows for s in w['samples']]
    assert samples and all(s['ui']['deniedReads'] == 0 for s in samples)
    out = {
        'peak_inflight': max(peaks),
        'ui_rss_mib': max(s['ui']['rss'] for s in samples) / 2**20,
        'ui_connections': max(s['ui']['connections'] for s in samples),
        'ui_cores': sum(
            sum(w['samples'][-1]['ui']['cpu'].values())
            - sum(w['samples'][0]['ui']['cpu'].values())
            for w in windows
        )
        / 1000
        / sum(w['samples'][-1]['t'] - w['samples'][0]['t'] for w in windows),
    }
    for pod in ('api-' + str(mode == 'multi').lower() + '-main', 'archive'):
        label = 'api' if pod.startswith('api') else 'storage'
        cpu = wall = 0
        rss = []
        for w in windows:
            points = [s for s in w['samples'] if pod in (s['pods'] or {})]
            if len(points) < 2:
                continue
            rss.extend(
                s['pods'][pod]['rss'] for s in points if 'rss' in s['pods'][pod]
            )
            cpu += (
                points[-1]['pods'][pod]['cpuNs']
                - points[0]['pods'][pod]['cpuNs']
            )
            wall += points[-1]['t'] - points[0]['t']
        if rss:
            out[label + '_rss_mib'] = max(rss) / 2**20
        if wall:
            out[label + '_cores'] = cpu / wall / 1e6
    return out


def paired():
    rows = []
    totals = Counter()
    schedule = {}
    snapshots = set()
    for root in sorted(Path('raw').glob('readers-*')):
        _, mode, a, b = root.name.split('-')
        for reader in ['direct', 'api']:
            p = root / reader
            assert text(p / 'before.txt') == text(p / 'after.txt')
            snapshots.add(text(p / 'before.txt'))
            gates = json.loads(text(p / 'gates.json'))
            assert (
                gates['denied'] == [403] * (4 if mode == 'multi' else 0)
                and len(gates['aborts']) == 4
            )
            totals['denied'] += len(gates['denied'])
            totals['retries'] += len(gates['aborts'])
            assert len(gates['follow']) == (2 if reader == 'api' else 0)
            for g in gates['follow']:
                assert g['overload'] == 429 and len(g['first']) == g[
                    'limit'
                ] == (4 if mode == 'multi' else 16)
                totals['follow_rounds'] += 1
            if reader == 'api' and mode == 'multi':
                revoke = json.loads(text(p / 'renewal.json'))
                assert (
                    revoke['newRequest'] == 403 and revoke['elapsed'] >= 19990
                )
                totals['existing_after_deadline'] += int(
                    not revoke['existingEnded']
                    or revoke['msAfterDenial'] > 15000
                )
            windows = read(p / '0.jsonl')
            assert len(windows) == 7
            for w in windows:
                assert w['reader'] == reader and w['mode'] == mode
                assert (
                    len(w['rows'])
                    == (9 if w['submit'] else 8) * w['duration'] // 1000
                )
                assert len(w['logs']) == w['n']
                assert all(
                    r['status'] == 200 and not r.get('error')
                    for r in w['rows'] + w['logs']
                )
                k = mode, a, b, w['id'], w['submit']
                calls = sorted(
                    (r['tenant'], r['pod'], r['source'], r['at'])
                    for r in w['logs']
                )
                assert schedule.setdefault(k, calls) == calls
                if w['pattern'] != 'warm':
                    totals.update(r['op'] for r in w['rows'] + w['logs'])
            for write in [False, True]:
                selected = [
                    w
                    for w in windows
                    if w['submit'] == write and w['pattern'] != 'warm'
                ]
                loaded = [w for w in selected if w['pattern'] == 'random']
                logs = [r for w in loaded for r in w['logs']]
                assert len(logs) == (600 if write else 480)
                row = dict(mode=mode, host=a + b, reader=reader, writes=write)
                row.update(summarize_resources(loaded, mode))
                row['log_bytes'] = sum(r['bytes'] for r in logs)
                row['schedule_delay_ms'] = p95(
                    [r['sent'] - r['at'] for r in logs]
                )
                for source in ['all', 'live', 'past']:
                    for pod in ['both', 'live-pod', 'init-driver']:
                        group = [
                            r
                            for r in logs
                            if (source == 'all' or r['source'] == source)
                            and (pod == 'both' or r['pod'] == pod)
                        ]
                        for metric in ['first', 'ms']:
                            row[source + '_' + pod + '_' + metric] = p95(
                                [r[metric] for r in group]
                            )
                for op in (
                    ['list', 'tasks', 'submit'] if write else ['list', 'tasks']
                ):
                    for phase in ['baseline', 'random']:
                        times = [
                            r['ms']
                            for w in selected
                            if w['pattern'] == phase
                            for r in w['rows']
                            if r['op'] == op
                        ]
                        assert len(times) == (
                            120 if op == 'submit' else 480 if write else 384
                        )
                        row[op + '_' + phase] = p95(times)
                    row[op + '_change'] = 100 * (
                        row[op + '_random'] / row[op + '_baseline'] - 1
                    )
                rows.append(row)
    print(totals)
    assert len(snapshots) == 1 and len(rows) == 32
    table('paired', rows)
    for mode in ['standalone', 'multi']:
        for write in [False, True]:
            subset = [
                r for r in rows if r['mode'] == mode and r['writes'] == write
            ]
            for name in (
                'all_both_first',
                'past_init-driver_ms',
                'live_init-driver_ms',
                'list_change',
                'tasks_change',
                'submit_change',
            ):
                if name not in subset[0]:
                    continue
                direct, api = [
                    [r[name] for r in subset if r['reader'] == reader]
                    for reader in ['direct', 'api']
                ]
                print(
                    mode,
                    write,
                    name,
                    round(mean(direct), 2),
                    round(mean(api), 2),
                    [round(x, 1) for x in api],
                )


def transfers():
    values = []
    for root in sorted(Path('raw').glob('profile-*')):
        _, mode, host, _ = root.name.split('-')
        if mode == 'isolation':
            continue
        records = read(root / 'results.jsonl')
        assert len(records) == 252
        groups = defaultdict(list)
        pairs = {}
        for r in records:
            assert (
                r['mode'] == mode
                and r['ok']
                and r['bytes'] == r['size'] * 2**20
                and r['status'] == 200
            )
            key = r['size'], r['source'], r['round'], r['tenant']
            assert pairs.setdefault(key, r['digest']) == r['digest']
            if r['round']:
                groups[r['source'], r['size'], r['reader']].append(r)
        assert len(pairs) == 126
        for (source, size, reader), group in sorted(groups.items()):
            assert len(group) == 20
            values.append(
                dict(
                    mode=mode,
                    host=host,
                    reader=reader,
                    source=source,
                    size=size,
                    first=p95([r['first'] for r in group]),
                    ms=p95([r['ms'] for r in group]),
                )
            )
    assert len(values) == 48
    table('transfers', values)
    for mode in ['standalone', 'multi']:
        for source in ['live', 'past']:
            for size in [1, 10, 100]:
                print(
                    mode,
                    source,
                    size,
                    [
                        round(
                            mean(
                                r['ms']
                                for r in values
                                if r['mode'] == mode
                                and r['source'] == source
                                and r['size'] == size
                                and r['reader'] == reader
                            ),
                            1,
                        )
                        for reader in ['direct', 'api']
                    ],
                )


def rollout():
    isolation = read(Path('raw/profile-isolation-0-0/results.jsonl'))
    for mode in ['multi', 'standalone']:
        iso = [r for r in isolation if r['mode'] == mode]
        assert (
            len(iso) == 2
            and iso[0]['limit'] == (4 if mode == 'multi' else 16)
            and iso[1]['rollback'] == 'passed'
        )
        rows = read(Path('raw/rolling/readers-' + mode + '-0-0/results.jsonl'))
        assert rows[-1]['complete']
        nets = [r for r in rows if 'backend' in r]
        assert len(nets) == 6 and all(
            r['backend'] and not r['store'] and not r['kubernetes']
            for r in nets
        )
        traffic = [r['transitionReads'] for r in rows if 'transitionReads' in r]
        assert len(traffic) == 3 and min(traffic) > 0
        responses = [r for r in rows if 'status' in r]
        assert all(r['status'] == r['expected'] for r in responses)
        assert sum(r['status'] == 200 for r in responses) == 40
        assert sum(r['status'] == 403 for r in responses) == (
            10 if mode == 'multi' else 0
        )
        assert all(
            r['bytes'] == (4096 if r['pod'] == 'live-pod' else 262144)
            for r in responses
            if r['status'] == 200
        )
        print(
            mode,
            'transition reads',
            traffic,
            'recovery ms',
            round(iso[0]['recoveryMs']),
        )


if __name__ == '__main__':
    rollout()
    transfers()
    paired()
