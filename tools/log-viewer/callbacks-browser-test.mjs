// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(new URL('../../web/package.json', import.meta.url));
const { chromium } = require('playwright');
const directory = await mkdtemp(path.join(os.tmpdir(), 'aicc-callback-viewer-test-'));
const source = process.env.VIEWER_SOURCE_DIR || path.dirname(fileURLToPath(import.meta.url));
const callId = '3def1cfe-52a7-4051-83a3-b7b372eed6e0';
const fixture = [
  { event: 'TOOL_CALL_HANDLED', tool: 'take_message', callId, isOk: true },
  { event: 'MODEL_MESSAGE_RECEIVED', wireType: 'response.function_call_arguments.done', contentFormat: 'JSON', callId, content: JSON.stringify({ name: 'take_message', arguments: '{}' }) },
  { event: 'MODEL_MESSAGE_SENDING', wireType: 'session.update', contentFormat: 'JSON', callId, content: JSON.stringify({ session: { tools: [{ name: 'take_message' }] } }) },
  { event: 'TOOL_CALL_HANDLED', tool: 'hangup', callId },
];
await writeFile(path.join(directory, 'aicc-20261203-000000.log'), fixture.map(record => JSON.stringify(record)).join('\n') + '\n');
const service = spawn(process.env.PYTHON || (process.platform === 'win32' ? 'python' : 'python3'), [path.join(source, 'server.py'), '--log-dir', directory, '--port', '0'], { windowsHide: true });
let browser;
try {
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Viewer start timeout')), 10000);
    service.on('error', reject);
    service.stdout.on('data', chunk => { const match = String(chunk).match(/http:\/\/127\.0\.0\.1:\d+\//); if (match) { clearTimeout(timer); resolve(match[0]); } });
    service.stderr.on('data', chunk => process.stderr.write(chunk));
  });
  assert.equal((await fetch(url + 'callback-tasks?callId=invalid')).status, 400);
  assert.equal((await fetch(url + 'callback-tasks?callId=' + callId)).status, 503);
  browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || undefined });
  const page = await browser.newPage({ viewport: { width: 1024, height: 768 } });
  const errors = []; page.on('pageerror', error => errors.push(error.message));
  let task = { id: 'task-1', callId, status: 'CLAIMED', handledByName: '坐席甲', phoneNumber: '13800138000', createdAt: '2026-12-03T00:00:00Z', message: '请明天上午回电\n<img src=x onerror="window.injected=true">' }, errorStatus = 0;
  await page.route('**/callback-tasks?**', async route => {
    assert.equal(route.request().method(), 'GET');
    assert.equal(new URL(route.request().url()).searchParams.get('callId'), callId);
    await new Promise(resolve => setTimeout(resolve, 50));
    await route.fulfill({ status: errorStatus || 200, contentType: 'application/json', body: JSON.stringify(errorStatus ? { error: '回访查询暂时不可用' } : { items: task ? [task] : [], hasMore: false }) });
  });
  await page.goto(url);
  await page.locator('#reset').click();
  await page.waitForFunction(() => document.querySelectorAll('#rows button').length >= 4);
  const entries = page.locator('#rows button').filter({ hasText: '查看回访任务' });
  assert.equal(await entries.count(), 2, 'only actual take_message records get an entry');
  const headers = await page.locator('thead').first().locator('th').allTextContents();
  assert.equal(headers[headers.indexOf('原始消息 / 内容') + 1], '回访任务');
  await entries.first().click();
  const dialog = page.getByRole('dialog', { name: '回访任务详情', exact: true });
  await page.waitForFunction(() => [...document.querySelectorAll('dialog')].some(node => node.textContent.includes('13800138000')));
  assert.match(await dialog.textContent(), /坐席甲/);
  assert.match(await dialog.textContent(), /处理中（CLAIMED）/);
  assert.equal(await dialog.locator('img').count(), 0);
  assert.equal(await page.evaluate(() => window.injected), undefined);
  task = { ...task, status: 'DONE' };
  await dialog.getByRole('button', { name: '刷新任务' }).click();
  await page.waitForFunction(() => [...document.querySelectorAll('dialog')].some(node => node.textContent.includes('已完成（DONE）')));
  task = null;
  await dialog.getByRole('button', { name: '刷新任务' }).click();
  await page.waitForFunction(() => [...document.querySelectorAll('dialog')].some(node => node.textContent.includes('当前未找到')));
  errorStatus = 503;
  await dialog.getByRole('button', { name: '刷新任务' }).click();
  await page.waitForFunction(() => [...document.querySelectorAll('dialog')].some(node => node.textContent.includes('回访查询暂时不可用')));
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  assert.deepEqual(errors, []);
  console.log('PASS: callback entry placement, actual tool records only, current task details, status refresh, empty and error states, literal message rendering, 1024px layout');
} finally {
  await browser?.close();
  if (service.pid && service.exitCode === null) { const exited = once(service, 'exit'); service.kill(); await exited; }
  await rm(directory, { recursive: true, force: true });
}
