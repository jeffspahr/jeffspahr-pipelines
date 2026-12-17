# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Summarize the independent API reader trials. Run inside this directory."""
from collections import Counter
import csv
import gzip
import json
from math import ceil
from pathlib import Path
import sys

base = Path(sys.argv[1]) if len(sys.argv) > 1 else Path('raw')


def p95(values):
    v = sorted(values)
    return v[ceil(0.95 * len(v)) - 1] if v else None


def lines(path):
    if path.exists():
        return path.read_text().splitlines()
    return gzip.decompress(Path(str(path) + '.gz').read_bytes()).decode().splitlines()


def peak(logs):
    events = []
    for r in logs:
        events.extend([(r['sent'], 1), (r['sent'] + r['ms'], -1)])
    high = pending = 0
    for _, change in sorted(events):
        pending += change
        high = max(high, pending)
    return high


def report(root):
    _, mode, _, order = root.name.split('-')
    folder = root / 'api'
    assert lines(folder / 'before.txt') == lines(folder / 'after.txt')
    data = list(map(json.loads, lines(folder / '0.jsonl')))
    assert len(data) == 24
    levels = set()
    for i in range(0, len(data), 3):
        baseline, trial, recovery = data[i:i+3]
        profile, level = trial['profile'], trial['level']
        levels.add((profile, level))
        waits, restarts = map(int, lines(folder / f'{level}-{profile}-waits.txt'))
        assert not restarts
        result = dict(mode=mode, order=order, profile=profile, viewers=level, wait_messages=waits)
        for w, step, expected in zip((baseline, trial, recovery), ('baseline', profile, 'recovery'), (0, 2*level, 16)):
            assert (w['mode'], w['reader'], w['profile'], w['level'], w['pattern']) == (mode,'api',profile,level,step)
            assert len(w['logs']) == expected
            assert w['stats']['deniedReads'] == 0
            assert len(w['rows']) == 8*w['duration']//1000
            for op in ['list','tasks']:
                calls = [r for r in w['rows'] if r['op']==op]
                assert len(calls)==4*w['duration']//1000
                result[f'{op}_{step if step!=profile else "load"}_ms'] = p95(r['ms'] for r in calls if 'error' not in r)
            result[f'{step if step!=profile else "load"}_control_errors'] = sum('error' in r for r in w['rows'])
        logs = trial['logs']
        if profile=='wave':
            assert Counter(r['at'] for r in logs)=={1000:level,11000:level}
        else:
            assert len(set(r['at'] for r in logs)) == 2*level
        ok = [r for r in logs if 'error' not in r]
        rejected = [r for r in logs if r.get('status')==429]
        result.update(
            offered=len(logs), completed=len(ok), rejected=len(rejected),
            retry=sum(r.get('retry')=='2' for r in rejected),
            other_errors=len(logs)-len(ok)-len(rejected),
            peak=peak(logs), dispatch_p95_ms=p95(r['sent']-r['at'] for r in logs),
            first_p95_ms=p95(r['first'] for r in ok), complete_p95_ms=p95(r['ms'] for r in ok),
            second_tenant_ok=sum(r['tenant']=='b' for r in ok), second_tenant_offered=sum(r['tenant']=='b' for r in logs),
            recovery_completed=sum('error' not in r for r in recovery['logs']),
            recovery_p95_ms=p95(r['ms'] for r in recovery['logs'] if 'error' not in r),
            ui_end_mib=trial['stats']['rss']/2**20, ui_connections=trial['stats']['connections'])
        for op in ['list','tasks']:
            for phase in ['load','recovery']:
                result[f'{op}_{phase}_change_pct'] = (result[f'{op}_{phase}_ms']/result[f'{op}_baseline_ms'] - 1)*100
        result['budget_pass'] = all(result[f'{op}_load_change_pct']<10 for op in ('list','tasks')) and not any(
            result[k] for k in ('load_control_errors','baseline_control_errors','recovery_control_errors'))
        yield {k:round(v,3) if isinstance(v,float) else v for k,v in result.items()}
    assert len(levels)==8


if __name__ == '__main__':
    rows = [r for root in sorted(base.glob('readers-*')) for r in report(root)]
    assert len(rows)==32
    writer = csv.DictWriter(sys.stdout, fieldnames=rows[0], lineterminator='\n')
    writer.writeheader()
    writer.writerows(rows)
