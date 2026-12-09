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
const archived = path.join(directory, 'aicc-20261130-120000.log');
const historical = { time: '2026-11-30T12:00:00Z', event: 'MODEL_BOT_TRANSCRIPT', callId: 'historical-call', content: '完整历史对话', contentPart: 1, contentParts: 1, contentFormat: 'TEXT' };
const archiveText = [historical, ...Array.from({ length: 4500 }, (_, index) => ({ event: 'ARCHIVE_FILLER', index, msg: 'x'.repeat(1000) }))].map(record => JSON.stringify(record)).join('\n') + '\n';
await writeFile(archived, archiveText);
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
  await page.waitForFunction(() => document.querySelector('#event-summary').textContent.includes('已选 4 项'));
  assert.equal(await page.locator('#rows tr').count(), 0);
  assert.equal(await page.locator('#advanced-filter-status').isVisible(), true);
  const defaultSelections = await page.locator('#event-options input:checked').evaluateAll(nodes => nodes.map(node => node.value).sort());
  assert.deepEqual(defaultSelections, ['MODEL_BOT_TRANSCRIPT', 'MODEL_CALLER_TRANSCRIPT', 'TOOL_CALL_HANDLED', 'TOOL_CALL_REQUESTED']);
  await reset();
  await waitRows(6); // Five application records and the file boundary record.
  await page.waitForFunction(expected => document.querySelector('#log-path-value').textContent === expected, path.resolve(log));
  const moreFilters = page.locator('#advanced-filters > summary');
  for (const field of ['event', 'callId', 'requestId']) assert.equal(await page.locator('#' + field).isVisible(), true);
  assert.equal(await page.locator('#level').isVisible(), false);
  const logHeight = () => page.locator('.table-scroll').evaluate(node => node.clientHeight);
  const collapsedHeight = await logHeight();
  await moreFilters.focus();
  await moreFilters.press('Enter');
  assert.ok(await logHeight() < collapsedHeight, 'collapsing filters should extend the log viewport');
  await page.locator('#level').selectOption('ERROR');
  await moreFilters.click();
  assert.equal(await page.locator('#level').isVisible(), false);
  assert.equal(await page.locator('#advanced-filter-status').isVisible(), true);
  await waitRows(1);
  await reset();
  assert.equal(await page.locator('#advanced-filter-status').isVisible(), false);
  await waitRows(6);
  await moreFilters.click();
  await page.locator('#event-summary').click();
  await page.getByRole('checkbox', { name: 'HTTP_REQUEST_COMPLETED', exact: true }).check();
  await page.getByRole('checkbox', { name: 'PARTY_STATE_CHANGED', exact: true }).check();
  await waitRows(2);
  assert.match(await page.locator('#event-summary').textContent(), /已选 2 项/);
  await page.locator('#level').selectOption('ERROR');
  await waitRows(1);
  await page.locator('#level').selectOption('');
  await page.getByRole('checkbox', { name: 'HTTP_REQUEST_COMPLETED', exact: true }).uncheck();
  await waitRows(1);
  await page.locator('#clear-events').click();
  await waitRows(6);
  await page.getByRole('checkbox', { name: 'MODEL_BOT_TRANSCRIPT', exact: true }).check();
  await waitRows(0);
  await reset();
  assert.equal(await page.getByRole('checkbox', { name: 'MODEL_BOT_TRANSCRIPT', exact: true }).isChecked(), false);
  await waitRows(6);
  await page.locator('#event-summary').click();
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
  await page.waitForFunction(expected => document.querySelector('#log-path-value').textContent === expected, path.resolve(rotated));
  await page.waitForFunction(() => document.getElementById('source').textContent.includes('130000'));
  await page.locator('#event').fill('ROTATED');
  await waitRows(1);
  await reset();
  await page.route('**/history?**', async route => {
    await new Promise(resolve => setTimeout(resolve, 50));
    await route.continue();
  });
  await page.locator('#callId').fill('historical-call');
  await waitRows(0);
  await page.locator('#history').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(1);
  assert.match(await page.locator('#rows').textContent(), /完整历史对话/);
  assert.match(await page.locator('#rows').textContent(), /2026/);
  await page.locator('.event-button').click();
  assert.equal(await page.locator('#content').textContent(), '完整历史对话');
  await page.locator('#close').click();
  await page.locator('#from').fill('2026-11-30T12:00');
  await page.locator('#to').fill('2026-11-30T12:00');
  await page.locator('[data-group="model"]').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(1);
  await page.locator('#text').fill('no-such-history');
  await waitRows(0);
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await reset();
  await waitRows(500);
  await page.locator('#older').click();
  await waitRows(500);
  assert.match(await page.locator('#source').textContent(), /服务器历史/);
  await page.locator('#callId').fill('historical-call');
  await page.locator('#live').click();
  await waitRows(0);
  await reset();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('实时已连接'));
  await appendFile(rotated, JSON.stringify({ event: 'LIVE_AFTER_HISTORY', msg: 'live after archive search' }) + '\n');
  await page.locator('#event').fill('LIVE_AFTER_HISTORY');
  await waitRows(1);
  await reset();
  await page.setViewportSize({ width: 1024, height: 768 });
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, 'page overflow at 1024px');
  assert.equal(await page.evaluate(() => [...document.querySelectorAll('#rows tr')].every(row => row.getBoundingClientRect().height <= 36)), true, 'dated log rows exceed 36px');
  const exportRecords = [
    { time: '2026-11-29T11:00:00Z', event: 'MODEL_CALLER_TRANSCRIPT', callId: 'export-call-a', content: '筛选时间之前的用户问题' },
    { time: '2026-11-29T12:00:00Z', event: 'EXPORT_MATCH', callId: 'export-call-a' },
    { time: '2026-11-29T12:00:00Z', event: 'EXPORT_OTHER', callId: 'export-call-b' },
    ...Array.from({ length: 601 }, (_, index) => ({ time: '2026-11-29T12:00:01Z', event: 'MODEL_BOT_TRANSCRIPT', callId: index % 2 ? 'export-call-b' : 'export-call-a', content: `分页回答 ${index}` })),
    { event: 'MODEL_CALLER_TRANSCRIPT', callId: 'unmatched-call', content: '不应导出的对话' },
    { time: '2026-11-29T12:00:02Z', event: 'MODEL_TOOL_ARGUMENTS', callId: 'export-call-a', toolCallId: 'export-tool', toolName: 'take_message', content: '{"message":"1220房，两瓶水"}' },
    { time: '2026-11-29T12:00:02Z', event: 'TOOL_CALL_REQUESTED', callId: 'export-call-a', toolCallId: 'export-tool', tool: 'take_message' },
    { time: '2026-11-29T12:00:03Z', event: 'TOOL_CALL_HANDLED', callId: 'export-call-a', toolCallId: 'export-tool', tool: 'take_message', isOk: true },
  ];
  await writeFile(path.join(directory, 'aicc-20261129-120000.log'), exportRecords.map(record => JSON.stringify(record)).join('\n') + '\n');
  await page.locator('#event').fill('EXPORT_');
  await page.locator('#from').fill('2026-11-29T12:00');
  await page.locator('#to').fill('2026-11-29T12:00');
  await page.locator('#history').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(2);
  await page.locator('#event').fill('');
  await page.locator('#event-summary').click();
  await page.getByRole('checkbox', { name: 'EXPORT_MATCH', exact: true }).check();
  await page.getByRole('checkbox', { name: 'EXPORT_OTHER', exact: true }).check();
  await page.locator('#event-summary').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(2);
  const selectedQuery = page.waitForRequest(request => {
    const address = new URL(request.url());
    return address.pathname === '/history' && address.searchParams.getAll('events').join(',') === 'EXPORT_MATCH,EXPORT_OTHER';
  });
  const downloaded = page.waitForEvent('download');
  await page.locator('#export-conversation').click();
  await selectedQuery;
  const download = await downloaded;
  assert.match(download.suggestedFilename(), /^aicc-conversations-.*\.txt$/);
  const transcript = await readFile(await download.path(), 'utf8');
  assert.equal(transcript.match(/通话 ID：export-call-/g).length, 2);
  assert.match(transcript, /所选事件：EXPORT_MATCH；所选事件：EXPORT_OTHER/);
  assert.equal(transcript.match(/分页回答 \d+/g).length, 601);
  assert.match(transcript, /筛选时间之前的用户问题/);
  assert.match(transcript, /工具调用：take_message/);
  assert.match(transcript, /1220房，两瓶水/);
  assert.match(transcript, /执行成功/);
  assert.doesNotMatch(transcript, /不应导出的对话|ARCHIVE_FILLER/);
  assert.ok(transcript.indexOf('筛选时间之前的用户问题') < transcript.indexOf('分页回答 0'));
  await page.locator('#export-conversation').click();
  await page.locator('#export-conversation').click();
  await page.waitForFunction(() => document.getElementById('export-status').textContent.includes('已取消导出'));
  await page.locator('#event').fill('DOES_NOT_EXIST');
  await page.locator('#export-conversation').click();
  await page.waitForFunction(() => document.getElementById('export-status').textContent.includes('未匹配到通话'));
  await page.locator('#event').fill('EXPORT_MATCH');
  let exportReads = 0, partialDownloads = 0;
  const countDownload = () => partialDownloads++;
  const failExport = async route => {
    if (new URL(route.request().url()).searchParams.get('group') === 'ai' && ++exportReads === 2) await route.fulfill({ status: 503, body: 'fixture read failure' });
    else await route.fallback();
  };
  await page.route('**/history?**', failExport);
  page.on('download', countDownload);
  await page.locator('#export-conversation').click();
  await page.waitForFunction(() => document.getElementById('export-status').textContent.includes('导出失败'));
  assert.match(await page.locator('#notice').textContent(), /HTTP 503/);
  assert.equal(partialDownloads, 0, 'failed export must not download partial conversations');
  page.off('download', countDownload);
  await page.unroute('**/history?**', failExport);
  await reset();
  await page.locator('#event-summary').click();
  assert.equal(await page.evaluate(() => {
    const bounds = document.querySelector('.event-menu').getBoundingClientRect();
    return bounds.left >= 0 && bounds.right <= innerWidth;
  }), true, 'event multiselect overflows at 1024px');
  await page.getByRole('checkbox', { name: 'MODEL_CALLER_TRANSCRIPT', exact: true }).focus();
  assert.equal(await page.evaluate(() => document.activeElement.value), 'MODEL_CALLER_TRANSCRIPT');
  assert.match(await page.locator('.event-option').filter({ has: page.getByRole('checkbox', { name: 'MODEL_CALLER_TRANSCRIPT', exact: true }) }).textContent(), /用户语音的识别文本/);
  for (const [name, description] of [['rtp started', '启动 RTP'], ['invite accepted', '接受 SIP'], ['flow entered phase', '流程进入阶段']]) {
    const option = page.locator('.event-option').filter({ has: page.getByRole('checkbox', { name, exact: true }) });
    assert.match(await option.textContent(), new RegExp(description));
  }
  const eventScreenshot = path.join(root, 'logs/logging-validation/event-multiselect.png');
  await mkdir(path.dirname(eventScreenshot), { recursive: true });
  await page.screenshot({ path: eventScreenshot, fullPage: true });
  await page.locator('#event-summary').click();
  await page.setViewportSize({ width: 1280, height: 900 });
  const screenshot = path.join(root, 'logs/logging-validation/log-viewer.png');
  await mkdir(path.dirname(screenshot), { recursive: true });
  await page.screenshot({ path: screenshot, fullPage: true });
  const categoryRecords = [
    { event: 'HTTP_REQUEST_COMPLETED', callId: 'category-call' },
    { event: 'MODEL_CALLER_TRANSCRIPT', callId: 'category-call' },
    { event: 'SSE_OPENED', callId: 'category-call' },
    { msg: 'rtp started', callId: 'category-call' },
    { msg: 'invite accepted', callId: 'category-call' },
    { msg: 'flow entered phase', callId: 'category-call' },
    { msg: 'unfamiliar diagnostic', callId: 'category-call' },
    { event: 'AUDIO_SUMMARY', msg: 'rtp started', callId: 'category-call' },
  ];
  await appendFile(rotated, categoryRecords.map(record => JSON.stringify(record)).join('\n') + '\n');
  await page.locator('#live').click();
  await page.locator('#callId').fill('category-call');
  await waitRows(8);
  assert.deepEqual(await page.locator('thead th').allTextContents(), ['本地时间', '级别', '分类', '事件', '通话 / 请求 ID', '原始消息 / 内容', '回访任务']);
  for (const [name, category] of [['rtp started', 'AI 与音频'], ['invite accepted', '通话与交换机'], ['flow entered phase', 'AI 与音频'], ['MODEL_CALLER_TRANSCRIPT', '模型对话'], ['HTTP_REQUEST_COMPLETED', 'HTTP 请求'], ['SSE_OPENED', '事件流'], ['unfamiliar diagnostic', '其他']]) {
    const row = page.locator('#rows tr').filter({ has: page.getByRole('button', { name, exact: true }) });
    assert.equal(await row.locator('td').nth(2).textContent(), category);
  }
  await page.locator('[data-group="ai"]').click();
  await waitRows(4);
  await page.locator('#event-summary').click();
  await page.getByRole('checkbox', { name: 'rtp started', exact: true }).check();
  await waitRows(1);
  await page.locator('#event-summary').click();
  await page.route('**/history?**', async route => {
    await new Promise(resolve => setTimeout(resolve, 40));
    await route.fallback();
  });
  await page.locator('#history').click();
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(1);
  assert.match(await page.locator('#rows').textContent(), /rtp started/);
  await page.locator('#event').fill('invite');
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(0);
  await reset();
  await page.locator('#event').fill('flow entered');
  await page.locator('#callId').fill('category-call');
  await page.waitForFunction(() => document.getElementById('status').textContent.includes('已到最早记录'));
  await waitRows(1);
  await reset();
  await page.locator('#clear').click();
  await waitRows(0);
  const offline = await context.newPage();
  offline.on('pageerror', error => errors.push(error.message));
  await offline.goto(pathToFileURL(path.join(root, 'tools/log-viewer/index.html')).href);
  await offline.locator('#reset').click();
  await offline.locator('#advanced-filters > summary').click();
  const hostile = path.join(directory, 'import.log');
  await writeFile(hostile, JSON.stringify({ event: 'UNTRUSTED', msg: '<img src=x onerror="window.injected=true">' }) + '\nnot-json\n');
  await offline.locator('#files').setInputFiles(hostile);
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 2);
  assert.equal(await offline.locator('#rows img').count(), 0);
  assert.equal(await offline.evaluate(() => window.injected), undefined);
  assert.equal(await offline.locator('#live').isDisabled(), true);
  assert.equal(await offline.locator('#export-conversation').isDisabled(), true);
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
  const toolRows = [
    { event: 'TOOL_CALL_REQUESTED', tool: 'take_message', callId: 'tool-display', toolCallId: 'tool-display-id' },
    { event: 'TOOL_CALL_HANDLED', tool: 'take_message', callId: 'tool-display', toolCallId: 'tool-display-id', isOk: true, durationMs: 42 },
    { event: 'TOOL_CALL_HANDLED', tool: 'transfer_to_agent', callId: 'tool-display', toolCallId: 'tool-display-refused', isGuardRefusal: true, durationMs: 3 },
    { msg: 'flow entered phase', node: 'collect_request', callId: 'tool-display' },
  ];
  await offline.locator('#files').setInputFiles({ name: 'tool-display.log', mimeType: 'text/plain', buffer: Buffer.from(toolRows.map(item => JSON.stringify(item)).join('\n') + '\n') });
  await offline.locator('#callId').fill('tool-display');
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 4);
  const toolContent = await offline.locator('#rows td:nth-child(6)').allTextContents();
  assert.deepEqual(toolContent, ['进入 collect_request 节点', 'transfer_to_agent / 被拦截 / 3 ms', 'take_message / 成功 / 42 ms', 'take_message / 已请求 / —']);
  await offline.locator('#reset').click();
  await offline.locator('#files').setInputFiles(modelLog);
  await offline.waitForFunction(() => document.querySelectorAll('#rows tr').length === 5);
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
  await page.route('**/call-trace?**', route => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({
    summary: { durationSec: 35.2, terminationParty: '机器人', terminationEvidence: 'CALLER_ASKED_TO_END', anomalyCount: 1,
      anomalies: [{ time: '2026-12-04T10:30:20Z', message: 'model timeout', error: 'deadline exceeded' }] }, warnings: [],
  }) }));
  await page.locator('#live').click();
  await page.locator('#callId').fill('01a25483-da7a-73e3-8425-9a8bad954532');
  await page.waitForFunction(() => document.querySelector('#call-summary').textContent.includes('35.2 秒'));
  assert.match(await page.locator('#call-summary').textContent(), /挂断方：机器人/);
  assert.match(await page.locator('#call-summary').textContent(), /model timeout/);
  await page.locator('#callId').fill('');
  assert.equal(await page.locator('#call-summary').isHidden(), true);
  // Both files remain read-only to the viewer; its SSE cursor is independent.
  assert.equal(await readFile(archived, 'utf8'), archiveText);
  assert.equal(await readFile(rotated, 'utf8'), [
    { event: 'ROTATED', msg: 'from new process' },
    { event: 'LIVE_AFTER_HISTORY', msg: 'live after archive search' },
    ...categoryRecords,
  ].map(record => JSON.stringify(record)).join('\n') + '\n');
  console.log('PASS: live append, multi-event selection/clear/reset, filtered history and TXT export with repeated event parameters, filters, JSON detail, pause/resume, reconnect deduplication, rotation, server history beyond live caches, archive pagination, delayed history responses, return to live, grouped TXT export beyond 500 rows, whole conversations outside selection bounds, tool arguments/results, export cancellation and empty results, clear, offline import, model filter, complete multiline prompts, reordered and missing parts, text safety, keyboard focus and 1024px multiselect layout');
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
