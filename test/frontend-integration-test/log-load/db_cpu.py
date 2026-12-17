# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0
"""Fork fixture only. Read Linux counters from the host without polling SQL."""
import json
import os
from pathlib import Path
import sys
import time


def group(pid):
    line = Path(f'/proc/{pid}/cgroup').read_text().strip()
    assert line.startswith('0::/'), 'cgroup v2 required'
    return Path('/sys/fs/cgroup') / line[4:]


def stat(path):
    return {k: int(v) for k, v in map(str.split, (path/'cpu.stat').read_text().splitlines())}


def pressure(path):
    line = (path/'cpu.pressure').read_text().splitlines()[0]
    assert line.startswith('some ')
    return int(line.split('total=')[1])


def sample(db_pid, node_pid, db_mask, node_mask, stop):
    db, node = group(db_pid), group(node_pid)
    assert Path(f'/proc/{db_pid}/comm').read_text().strip() == 'mariadbd'
    previous = {}
    running = waiting = switches = exits = 0
    end = time.monotonic() + 300
    while not stop.exists():
        assert time.monotonic() < end
        for pid, mask, path in [(db_pid, db_mask, db), (node_pid, node_mask, node)]:
            assert os.sched_getaffinity(pid) == mask, (pid, mask, os.sched_getaffinity(pid))
            allowed = set()
            for part in (path/'cpuset.cpus.effective').read_text().strip().split(','):
                bounds = list(map(int, part.split('-')))
                allowed.update(range(bounds[0], bounds[-1]+1))
            assert allowed == mask, (allowed, mask)
        current = {}
        for task in Path(f'/proc/{db_pid}/task').iterdir():
            try:
                assert os.sched_getaffinity(int(task.name)) == db_mask
                values = tuple(map(int, (task/'schedstat').read_text().split()))
            except (FileNotFoundError, ProcessLookupError):
                continue
            current[task.name] = values
            # Count new threads from creation, never double count exited threads.
            old = previous.get(task.name, (0, 0, 0) if previous else values)
            cpu, delay, slices = (a-b for a, b in zip(values, old))
            assert min(cpu, delay, slices) >= 0
            running += cpu
            waiting += delay
            switches += slices
        exits += len(previous.keys() - current.keys())
        previous = current
        counters = stat(db)
        print(json.dumps(dict(ms=time.time_ns()/1e6, cpu=counters['usage_usec'],
            user=counters['user_usec'], system=counters['system_usec'],
            throttle=counters.get('throttled_usec', 0), pressure=pressure(db),
            run=running//1000, wait=waiting//1000, slices=switches, exits=exits,
            threads=len(current), node=stat(node)['usage_usec'],
            dbMask=sorted(db_mask), nodeMask=sorted(node_mask))), flush=True)
        time.sleep(.05)
    assert running > 0 and switches > 0 and waiting > 0, 'missing scheduler accounting'


if __name__ == '__main__':
    if sys.argv[1] == 'layout':
        # Prefer distinct guest cores for the two server vCPUs.
        ids = sorted(os.sched_getaffinity(0))
        def siblings(i):
            return Path(f'/sys/devices/system/cpu/cpu{i}/topology/thread_siblings_list').read_text()
        a = ids[-1]
        b = next(i for i in reversed(ids) if siblings(i) != siblings(a))
        drivers = [i for i in ids if i not in (a, b)]
        print(a, b, drivers[0], drivers[1])
    else:
        sample(int(sys.argv[1]), int(sys.argv[2]), set(map(int, sys.argv[3].split(','))),
               set(map(int, sys.argv[4].split(','))), Path(sys.argv[5]))
