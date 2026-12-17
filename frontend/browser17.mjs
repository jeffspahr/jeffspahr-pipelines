// Copyright 2026 The Kubeflow Authors
// SPDX-License-Identifier: Apache-2.0
import { chromium } from 'playwright';
import { fork } from 'node:child_process';
import { once } from 'node:events';
import { createServer, request } from 'node:http';
import { mkdtempSync, symlinkSync, rmSync } from 'node:fs';
import assert from 'node:assert/strict';
import { isolatedUI } from '../test/frontend-integration-test/log-load/gates.mjs';

const [mode, backend, phase = 'live'] = process.argv.slice(2);
const tmp = mkdtempSync('/tmp/kfp-web-');
symlinkSync(process.cwd() + '/build', tmp + '/static', 'dir');
let test,
  logs = [];
const api = createServer((req, res) => {
  const path = req.url.split('?')[0];
  if (path.endsWith('/log')) {
    const hit = { at: Date.now(), path, user: req.headers['kubeflow-userid'] };
    logs.push(hit);
    if (test === 'tabs' && !path.includes('limited')) {
      const count = logs.filter((row) => row.path === path).length;
      const line = 'live-a-live-pod'.padEnd(127) + '\n';
      const body = line.repeat(32 * count - 1) + ('now-' + count + '-records').padEnd(127) + '\n';
      if (path.includes('slow') && count === 1) setTimeout(finish, 13500);
      else finish();
      function finish() {
        hit.sent = Date.now();
        res.writeHead(200, { 'content-type': 'text/plain' });
        res.end(body);
      }
      return;
    }
    if (
      test === 'tabs' &&
      path.includes('limited') &&
      logs.filter((row) => row.path === path).length === 1
    ) {
      res.writeHead(429, { 'Retry-After': '15' });
      res.end('overloaded');
      return;
    }
    if (test === 'stall' || (test === 'switch' && path.includes('live-pod'))) {
      res.on('close', () => (hit.closed = true));
      return;
    }
    if (test === 'failure') {
      res.writeHead(503, { 'content-type': 'text/plain' });
      res.end('service unavailable');
      return;
    }
    if (backend) {
      const upstream = request(
        { host: '127.0.0.1', port: Number(backend), path, headers: req.headers },
        (incoming) => {
          res.writeHead(incoming.statusCode, incoming.headers);
          incoming.pipe(res);
        },
      );
      upstream.on('error', () => res.destroy());
      res.on('close', () => upstream.destroy());
      req.pipe(upstream);
      return;
    }
    const source = path.includes('imported') ? 'past' : 'live';
    const pod = path.split('/').at(-2);
    res.writeHead(test === 'denied' ? 403 : 200, { 'content-type': 'text/plain' });
    res.end(
      test === 'denied'
        ? 'denied'
        : ('' + source + '-a-' + pod.padEnd(120) + '\n').repeat(pod === 'live-pod' ? 32 : 2048),
    );
    return;
  }
  // Only metadata is synthetic. Keep the graph stable across Pod deletion.
  const run_id = path.split('/')[4],
    namespace = 'logs-a',
    experiment_id = 'test',
    state = test === 'tabs' ? 'RUNNING' : 'SUCCEEDED';
  const name = 'print',
    driver = test === 'driver';
  const pipeline_spec = {
    pipelineInfo: { name: 'log-load' },
    schemaVersion: '2.1.0',
    root: {
      dag: { tasks: { print: { taskInfo: { name }, componentRef: { name: 'comp-print' } } } },
    },
    components: { 'comp-print': { executorLabel: 'exec-print' } },
    deploymentSpec: { executors: { 'exec-print': { container: { image: 'unused-test-image' } } } },
  };
  const run = {
    run_id,
    namespace,
    experiment_id,
    display_name: 'Testing logs',
    state,
    created_at: '2026-12-01T00:00:00Z',
    finished_at: test === 'tabs' ? undefined : '2026-12-01T00:10:00Z',
    pipeline_spec,
  };
  const tasks = [
    { task_id: 'root', name: 'root', type: 'ROOT', state, run_id },
    {
      task_id: 'print-task',
      parent_task_id: 'root',
      name,
      display_name: name,
      type: 'RUNTIME',
      state,
      run_id,
      create_time: run.created_at,
      pods: [
        driver ? { name: 'init-driver', type: 'DRIVER' } : { name: 'live-pod', type: 'EXECUTOR' },
      ],
    },
  ];
  if (test === 'switch') {
    pipeline_spec.root.dag.tasks.next = {
      taskInfo: { name: 'next' },
      componentRef: { name: 'comp-print' },
      dependentTasks: ['print'],
    };
    tasks.push({
      ...tasks[1],
      task_id: 'next-task',
      name: 'next',
      display_name: 'next',
      pods: [{ name: 'init-driver', type: 'EXECUTOR' }],
    });
  }
  res.writeHead(200, { 'content-type': 'application/json' });
  res.end(
    JSON.stringify(
      path.endsWith('/tasks')
        ? { tasks }
        : path.includes('/runs/')
          ? run
          : path.includes('/experiments/')
            ? { namespace, experiment_id, display_name: 'Default' }
            : {},
    ),
  );
}).listen(0, '127.0.0.1');
await once(api, 'listening');
const browser = await chromium.launch({ channel: 'chrome' });
const evidence = (data) => console.log(JSON.stringify({ mode, phase, ...data }));
async function check(origin) {
  const root = origin + '/pipeline/';
  if (process.env.SWITCH) {
    test = 'switch';
    const page = await browser.newPage({
      extraHTTPHeaders: { 'kubeflow-userid': 'a@example.test' },
    });
    page.setDefaultTimeout(8000);
    await page.goto(root + '#/runs/details/run-a?ns=logs-a');
    await page.getByText('print', { exact: true }).first().click();
    await page.getByText('Logs', { exact: true }).first().click();
    await until(() => logs.length);
    await page.getByText('next', { exact: true }).first().click();
    await until(() => logs[0].closed);
    if (logs.length === 1) await page.getByText('Logs', { exact: true }).first().click();
    await page.getByText('live-a-init-driver', { exact: false }).first().waitFor();
    assert.equal(logs.length, 2);
    evidence({ test, firstClosed: logs[0].closed, paths: logs.map((h) => h.path) });
    await page.close();
    return;
  }
  if (process.env.TABS) {
    test = 'tabs';
    await Promise.all(
      ['normal', 'limited', 'offline', 'normal-b', 'slow'].map(async (name) => {
        const page = await browser.newPage({
          extraHTTPHeaders: { 'kubeflow-userid': 'a@example.test' },
        });
        page.setDefaultTimeout(22000);
        await page.goto(root + '#/runs/details/' + name + '?ns=logs-a');
        await page.getByText('print', { exact: true }).first().click();
        const first = page.waitForResponse((r) => r.url().includes('/k8s/pod/logs?'));
        await page.getByText('Logs', { exact: true }).first().click();
        const response = await first;
        assert.equal(response.status(), name === 'limited' ? 429 : 200);
        const hits = () =>
          logs.filter((h) => h.path === '/apis/v2/runs/' + name + '/nodes/live-pod/log');
        const next = page.waitForResponse((r) => r.url().includes('/k8s/pod/logs?'), {
          timeout: 32000,
        });
        let reconnect;
        if (name === 'offline') {
          await page.context().setOffline(true);
          await page.waitForTimeout(13500);
          assert.equal(hits().length, 1);
          reconnect = Date.now();
          await page.context().setOffline(false);
        }
        const second = await next;
        assert.equal(second.status(), 200);
        await page
          .getByText(name === 'limited' ? 'live-a-live-pod' : 'now-2-records', { exact: false })
          .first()
          .waitFor();
        const rows = hits();
        assert.equal(rows.length, 2);
        if (name !== 'limited') assert.ok(rows[1].at > rows[0].sent);
        const interval = rows[1].at - rows[0].at;
        const sizes = [(await response.body()).length, (await second.body()).length];
        assert.deepEqual(sizes, name === 'limited' ? [10, 4096] : [4096, 8192]);
        evidence({
          test,
          name,
          first: response.status(),
          second: second.status(),
          interval,
          bytes: sizes,
          afterFinishMs: rows[1].at - rows[0].sent,
          reconnectGap: reconnect ? rows[1].at - reconnect : null,
        });
        if (name === 'limited') assert.ok(interval >= 15000);
        if (name === 'offline') assert.ok(rows[1].at - reconnect > 1000);
        if (name.startsWith('normal')) assert.ok(interval >= 9950 && interval < 15000);
        await page.close();
      }),
    );
    return;
  }
  for (test of phase === 'deleted'
    ? ['executor', 'driver']
    : [
        'executor',
        'driver',
        'imported',
        'failure',
        ...(mode === 'multi' ? ['denied'] : []),
        'stall',
      ]) {
    logs = [];
    const tenant = test === 'denied' ? 'b' : 'a';
    const page = await browser.newPage({
      extraHTTPHeaders: { 'kubeflow-userid': tenant + '@example.test' },
    });
    page.setDefaultTimeout(12000);
    const outside = [];
    await page.route('**/*', (route) => {
      if (new URL(route.request().url()).origin === origin) return route.continue();
      outside.push(new URL(route.request().url()).origin);
      return route.abort();
    });
    const run = test === 'imported' ? 'imported-a' : 'run-a';
    const pod = test === 'driver' ? 'init-driver' : 'live-pod';
    const requestLog = (r) => r.url().includes('/k8s/pod/logs?');
    try {
      await page.goto(root + '#/runs/details/' + run + '?ns=logs-a');
      await page.getByText('print', { exact: true }).first().click();
      const result = page.waitForEvent(test === 'stall' ? 'requestfailed' : 'response', requestLog);
      await page.getByText('Logs', { exact: true }).first().click();
      if (test === 'stall') {
        await until(() => logs.length);
        await page.evaluate(() => (location.hash = '/runs'));
        const failed = await result;
        assert.match(failed.failure().errorText, /ABORTED/);
        await page.waitForTimeout(2000);
        evidence({
          test,
          aborted: failed.failure().errorText,
          apiClosedWithinTwoSeconds: !!logs[0].closed,
        });
      } else {
        const response = await result;
        assert.equal(response.status(), test === 'denied' ? 403 : test === 'failure' ? 503 : 200);
        const body = await response.text();
        if (response.ok()) {
          const source = test === 'imported' || phase === 'deleted' ? 'past' : 'live';
          const marker = source + '-a-' + pod;
          assert.equal(
            body,
            (source + '-a-' + pod.padEnd(120) + '\n').repeat(pod === 'live-pod' ? 32 : 2048),
          );
          await page.getByText(marker, { exact: false }).first().waitFor();
        } else {
          await page.getByText('Failed to retrieve pod logs.', { exact: false }).first().waitFor();
          assert.doesNotMatch(body, /live-a-|past-a-/);
        }
        evidence({ test, status: response.status(), bytes: body.length });
      }
      assert.equal(logs.length, 1);
      assert.equal(logs[0].path, '/apis/v2/runs/' + run + '/nodes/' + pod + '/log');
      assert.equal(logs[0].user, tenant + '@example.test');
      assert.deepEqual(outside, []);
    } catch (err) {
      console.error(test, logs, outside, (await page.locator('body').innerText()).slice(0, 500));
      throw err;
    } finally {
      await page.close();
    }
  }
}
async function until(fn) {
  for (let i = 0; i < 100; i++) {
    if (fn()) return;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw Error('no forwarded request');
}
try {
  if (backend) await isolatedUI(api.address().port, tmp, mode, check);
  else {
    const ui = fork(
      '../test/frontend-integration-test/log-load/ui.mjs',
      [String(api.address().port), '0', tmp, mode, 'api'],
      { stdio: ['ignore', 2, 2, 'ipc'] },
    );
    try {
      const [ready] = await once(ui, 'message');
      await check('http://127.0.0.1:' + ready.port);
      const stats = once(ui, 'message');
      ui.send('sample');
      const [{ deniedReads }] = await stats;
      assert.equal(deniedReads, 0);
      evidence({ deniedReads });
    } finally {
      ui.kill();
    }
  }
  evidence({ passed: true, isolated: !!backend });
} finally {
  await browser.close();
  api.closeAllConnections();
  api.close();
  rmSync(tmp, { recursive: true, force: true });
}
