// SPDX-License-Identifier: Apache-2.0
// Run from the repository root after installing web development dependencies.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { appendFile, mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { createHash } from 'node:crypto';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const require = createRequire(new URL('../../web/package.json', import.meta.url));
const { chromium } = require('playwright');
const root = fileURLToPath(new URL('../../', import.meta.url));
const directory = await mkdtemp(path.join(os.tmpdir(), 'aicc-log-viewer-test-'));
const log = path.join(directory, 'aicc-20261201-120000.log');
const seed = [
  { time: '2026-12-01T12:00:00Z', level: 'INFO', event: 'HTTP_REQUEST_COMPLETED', requestId: 'request-a', callId: 'call-a', msg: 'request completed', status: 200 },
  { time: '2026-12-01T12:00:01Z', level: 'INFO', event: 'CALL_OPERATION_RESULT', requestId: 'request-a', callId: 'call-a', msg: 'call operation returned', outcome: 'ACCEPTED' },
  { time: '2026-12-01T12:00:02Z', level: 'ERROR', event: 'PARTY_STATE_CHANGED', callId: 'call-b', channelId: 'channel-b', msg: 'party state changed', state: 'RELEASED' },
  { time: '2026-12-01T12:00:03Z', level: 'INFO', event: 'MODEL_RESPONSE_STARTED', callId: 'call-b', msg: 'model response started', turn: 1 },
  { time: '2026-12-01T12:00:04Z', level: 'INFO', event: 'AUDIO_SUMMARY', callId: 'call-b', msg: 'ai rtp summary', framesSent: 900 },
];
await writeFile(log, seed.map(item => JSON.stringify(item)).join('\n') + '\n');
const credentialsFile = path.join(directory, 'password.json');
const username = 'logs', password = 'browser-test-fixture-password';
await writeFile(credentialsFile, JSON.stringify({ username, passwordHash: createHash('sha256').update(password).digest('hex') }));
const service = spawn(process.env.PYTHON || (process.platform === 'win32' ? 'python' : 'python3'),
  [path.join(root, 'tools/log-viewer/server.py'), '--log-dir', directory, '--port', '0', '--password-file', credentialsFile],
  { windowsHide: true, env: { ...process.env, PYTHONDONTWRITEBYTECODE: '1' } });
let browser;
try {
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Viewer did not start')), 10000);
    service.on('error', error => { clearTimeout(timer); reject(error); });
    service.on('exit', code => { clearTimeout(timer); reject(new Error(`Viewer exited: ${code}`)); });
    service.stdout.on('data', chunk => {
      const match = String(chunk).match(/http:\/\/127\.0\.0\.1:\d+\//);
      if (match) { clearTimeout(timer); resolve(match[0]); }
    });
    service.stderr.on('data', chunk => process.stderr.write(chunk));
  });
  browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || undefined });
  assert.equal((await fetch(url)).status, 401);
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, timezoneId: 'UTC', httpCredentials: { username, password } });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  const waitRows = count => page.waitForFunction(expected => document.querySelectorAll('#rows tr').length === expected, count);
  const reset = async () => { await page.locator('#reset').click(); };
  await page.goto(url);
  await waitRows(6); // Five application records and the file boundary record.
  await page.locator('[data-group="http"]').click();
  await waitRows(1);
  await reset();
  await page.locator('#callId').fill('call-b');
  await waitRows(3);
  await page.locator('#level').selectOption('ERROR');
  await waitRows(1);
  await page.locator('.event-button').click();
  assert.match(await page.locator('#json').textContent(), /channel-b/);
  await page.locator('#close').click();
  await reset();
  await page.locator('#requestId').fill('request-a');
  await waitRows(2);
  await reset();
  await page.locator('#channelId').fill('channel-b');
  await waitRows(1);
  await reset();
  await page.locator('#from').fill('2026-12-01T12:00:02');
  await page.locator('#to').fill('2026-12-01T12:00:03');
  await waitRows(2);
  await reset();
  await page.locator('#text').fill('framesSent');
  await waitRows(1);
  await reset();
  await page.locator('#pause').click();
  await appendFile(log, JSON.stringify({ event: 'LIVE_APPENDED', msg: 'appended after pause' }) + '\n');
  await page.waitForFunction(() => document.getElementById('meta').textContent.includes('新增 1 条'));
  assert.equal(await page.locator('#rows tr').count(), 6);
  await page.locator('#pause').click();
  await waitRows(7);
  await page.locator('#live').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('实时已连接'));
  await page.locator('#event').fill('LIVE_APPENDED');
  await waitRows(1);
  await reset();
  const rotated = path.join(directory, 'aicc-20261201-130000.log');
  await writeFile(rotated, JSON.stringify({ event: 'ROTATED', msg: 'from new process' }) + '\n');
  await page.waitForFunction(() => document.getElementById('source').textContent.includes('130000'));
  await page.locator('#event').fill('ROTATED');
  await waitRows(1);
  await reset();
  await page.setViewportSize({ width: 1024, height: 768 });
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, 'page overflow at 1024px');
  await page.setViewportSize({ width: 1280, height: 900 });
  const screenshot = path.join(root, 'logs/logging-validation/log-viewer.png');
  await mkdir(path.dirname(screenshot), { recursive: true });
  await page.screenshot({ path: screenshot, fullPage: true });
  await page.locator('#clear').click();
  await waitRows(0);
  const offline = await context.newPage();
  offline.on('pageerror', error => errors.push(error.message));
  await offline.goto(pathToFileURL(path.join(root, 'tools/log-viewer/index.html')).href);
  const hostile = path.join(directory, 'import.log');
  await writeFile(hostile, JSON.stringify({ event: 'UNTRUSTED', msg: '<img src=x onerror="window.injected=true">' }) + '\nnot-json\n');
  await offline.locator('#files').setInputFiles(hostile);
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 2);
  assert.equal(await offline.locator('#rows img').count(), 0);
  assert.equal(await offline.evaluate(() => window.injected), undefined);
  assert.equal(await offline.locator('#live').isDisabled(), true);
  const prompt = 'Prompt starts\n' + '完整中文提示词\n'.repeat(4000) + '<img src=x onerror="window.injected=true">\nPrompt ends';
  const modelPayload = JSON.stringify({ type: 'session.update', session: { instructions: prompt, tools: [{ name: 'lookup', description: 'Tool description' }] } });
  const modelLog = path.join(directory, 'model.log');
  const split = 16000;
  const modelRecords = [
    { event: 'MODEL_MESSAGE_SENDING', callId: 'model-call', wireType: 'session.update', contentId: 'prompt-1', contentFormat: 'JSON', contentPart: 2, contentParts: 2, content: modelPayload.slice(split) },
    { event: 'MODEL_MESSAGE_SENDING', callId: 'model-call', wireType: 'session.update', contentId: 'prompt-1', contentFormat: 'JSON', contentPart: 1, contentParts: 2, content: modelPayload.slice(0, split) },
    { event: 'MODEL_BOT_TRANSCRIPT', callId: 'model-call', contentId: 'answer-1', contentFormat: 'TEXT', contentPart: 1, contentParts: 1, content: 'The complete answer\nSecond line' },
    { event: 'HTTP_REQUEST_COMPLETED', msg: 'unrelated' },
    { event: 'MODEL_MESSAGE_SENDING', callId: 'missing-call', contentId: 'incomplete', contentFormat: 'JSON', contentPart: 2, contentParts: 3, content: 'incomplete fragment' },
  ];
  await writeFile(modelLog, modelRecords.map(item => JSON.stringify(item)).join('\n') + '\n');
  await offline.locator('#files').setInputFiles(modelLog);
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 5);
  await offline.locator('[data-group="model"]').click();
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 4);
  await offline.locator('#callId').fill('model-call');
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 3);
  // Filter out part 2: detail assembly must still use all cached parts.
  await offline.locator('#text').fill('Prompt starts');
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 1);
  await offline.locator('.event-button').click();
  assert.equal(await offline.locator('#content-status').textContent(), '已合并 2 段');
  assert.ok((await offline.locator('#content').textContent()).includes(prompt), 'long prompt was truncated, escaped or joined out of order');
  assert.match(await offline.locator('#content').textContent(), /Tool description/);
  assert.equal(await offline.locator('#content img').count(), 0);
  assert.equal(await offline.evaluate(() => window.injected), undefined);
  await offline.locator('#close').click();
  await offline.locator('#text').fill('The complete answer');
  await offline.locator('.event-button').filter({ hasText: 'MODEL_BOT_TRANSCRIPT' }).click();
  assert.equal(await offline.locator('#content').textContent(), 'The complete answer\nSecond line');
  await offline.locator('#close').click();
  await offline.locator('#reset').click();
  await offline.locator('#callId').fill('missing-call');
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 1);
  await offline.locator('.event-button').click();
  assert.match(await offline.locator('#content-status').textContent(), /分段不完整/);
  await offline.locator('#close').click();
  await offline.locator('#reset').click();
  await offline.setViewportSize({ width: 1024, height: 768 });
  assert.equal(await offline.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, 'model viewer page overflow at 1024px');
  await offline.locator('.event-button').filter({ hasText: 'MODEL_BOT_TRANSCRIPT' }).click();
  assert.equal(await offline.evaluate(() => document.querySelector('#detail').scrollWidth <= document.querySelector('#detail').clientWidth), true, 'model detail overflow');
  await offline.locator('#close').click();
  assert.deepEqual(errors, []);
  // Both files remain read-only to the viewer; its SSE cursor is independent.
  assert.equal(await readFile(rotated, 'utf8'), JSON.stringify({ event: 'ROTATED', msg: 'from new process' }) + '\n');
  console.log('PASS: live append, filters, JSON detail, pause/resume, reconnect deduplication, rotation, clear, offline import, model filter, complete multiline prompts, reordered and missing parts, text safety, 1024px layout');
  console.log(`Screenshot: ${screenshot}`);
} finally {
  await browser?.close();
  if (service.pid && service.exitCode === null) {
    const exited = once(service, 'exit');
    service.kill();
    await exited;
  }
  await rm(directory, { recursive: true, force: true });
}
