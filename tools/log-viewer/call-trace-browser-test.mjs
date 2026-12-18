// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(new URL('../../web/package.json', import.meta.url));
const { chromium } = require('playwright');
const directory = await mkdtemp(path.join(os.tmpdir(), 'aicc-call-trace-test-'));
const source = process.env.VIEWER_SOURCE_DIR || path.dirname(fileURLToPath(import.meta.url));
const callId = '01a2409a-a652-7853-a61c-0129b2cb73e8';
const channelId = '01a2409a-a641-7ab9-a22e-7a51b4ac17de';
const sipId = 'Caller-AbC@192.168.2.218';
const fsDirectory = path.join(directory, 'fs'), sipDirectory = path.join(directory, 'sip');
await mkdir(fsDirectory); await mkdir(sipDirectory);
const rows = [
  { time: '2026-12-04T10:30:06Z', msg: 'invite accepted', callId, sipCallId: 'ai-leg@example', headers: { 'X-Aicc-Ani': '6666', 'X-Aicc-Did': '1001', 'X-Aicc-Channel-Id': channelId } },
  { time: '2026-12-04T10:30:20Z', msg: 'sip bye sent', callId, sipCallId: 'ai-leg@example', to: '10.1.91.58:5080' },
  { time: '2026-12-04T10:30:21Z', msg: 'request returned', requestId: 'original-request-id' },
];
await writeFile(path.join(directory, 'aicc-20261204-000000.log'), rows.map(row => JSON.stringify(row)).join('\n') + '\n');
await writeFile(path.join(fsDirectory, 'freeswitch.log'), `${channelId} 2026-12-04 10:30:06.000000 99.00% [INFO] sofia.c:1 receiving invite from 221.13.31.75:5442 call-id: ${sipId}\n${channelId} 2026-12-04 10:30:06.100000 99.00% [DEBUG] switch_core_media.c:8682 AUDIO RTP [sofia/external/6666@221.13.23.161:5080] 10.1.91.58 port 20044 -> 221.13.21.114 port 10128 codec: 0 ms: 20\n${channelId} c=IN IP4 221.13.21.114\n${channelId} 2026-12-04 10:30:20.100000 99.00% [DEBUG] mod_sofia.c:1 Sending BYE to sofia/external/6666@221.13.23.161\n`);
const packet = (startLine, stamp, source, destination, cseq) => ({ time: stamp, startLine, source, destination, headers: { 'call-id': [sipId], cseq: [cseq], via: ['SIP/2.0/UDP test;branch=branch-a'] } });
const invite = packet('INVITE sip:1001 SIP/2.0', '2026-12-04T18:30:06+08:00', '221.13.31.75:5442', '10.1.91.58:5080', '1 INVITE');
invite.headers['user-agent'] = ['NewRockTech OM20G-4S <img src=x onerror="window.injected=true">'];
invite.headers.contact = ['<sip:6666@222.85.230.225:5060>'];
const bye = packet('BYE sip:6666 SIP/2.0', '2026-12-04T18:30:20.200+08:00', '10.1.91.58:5080', '222.85.230.225:5060', '2 BYE');
await writeFile(path.join(sipDirectory, 'capture.sip.json'), JSON.stringify([invite, bye]));
const service = spawn(process.env.PYTHON || (process.platform === 'win32' ? 'python' : 'python3'),
  [path.join(source, 'server.py'), '--log-dir', directory, '--fs-log-dir', fsDirectory, '--sip-log-dir', sipDirectory, '--port', '0'], { windowsHide: true });
let browser;
try {
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Viewer start timeout')), 10000);
    service.on('error', error => { clearTimeout(timer); reject(error); });
    service.stdout.on('data', chunk => { const match = String(chunk).match(/http:\/\/127\.0\.0\.1:\d+\//); if (match) { clearTimeout(timer); resolve(match[0]); } });
    service.stderr.on('data', chunk => process.stderr.write(chunk));
  });
  browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || undefined });
  const page = await browser.newPage({ viewport: { width: 1024, height: 768 } });
  const errors = []; page.on('pageerror', error => errors.push(error.message));
  await page.route('**/call-trace?**', async route => { await new Promise(resolve => setTimeout(resolve, 50)); await route.continue(); });
  await page.goto(url);
  await page.locator('#reset').click();
  await page.getByRole('button', { name: '查看通话链路 ' + callId, exact: true }).first().waitFor();
  assert.equal(await page.getByRole('button', { name: 'original-request-id', exact: true }).count(), 1);
  await page.getByRole('button', { name: '查看通话链路 ' + callId, exact: true }).first().click();
  const dialog = page.getByRole('dialog', { name: '通话链路', exact: true });
  await dialog.getByText('NewRockTech OM20G-4S', { exact: false }).first().waitFor();
  assert.match(await dialog.textContent(), /6666/);
  assert.match(await dialog.textContent(), /1001/);
  assert.match(await dialog.textContent(), /221\.13\.31\.75:5442/);
  assert.match(await dialog.textContent(), /222\.85\.230\.225:5060/);
  assert.match(await dialog.textContent(), /来电侧 BYE 实际目的 IP／端口：222\.85\.230\.225:5060/);
  assert.match(await dialog.textContent(), /未发现来电侧 BYE 对应响应/);
  assert.match(await dialog.textContent(), /FreeSWITCH 原始日志/);
  assert.match(await dialog.textContent(), /AUDIO RTP/);
  assert.match(await dialog.textContent(), /c=IN IP4 221\.13\.21\.114/);
  assert.match(await dialog.textContent(), /说明/);
  assert.match(await dialog.textContent(), /建立 RTP 端点/);
  const fsSection = dialog.locator('.fs-log-section');
  const debugBox = fsSection.locator('input[type="checkbox"][value="DEBUG"]');
  await debugBox.waitFor();
  assert.equal(await debugBox.isChecked(), false);
  assert.ok(await fsSection.locator('tbody tr[data-level="INFO"]:visible').count() > 0);
  assert.equal(await fsSection.locator('tbody tr[data-level="DEBUG"]:visible').count(), 0);
  assert.match(await fsSection.locator('.fs-log-count').textContent(), /显示 1 \/ 4 条/);
  await debugBox.check();
  assert.ok(await fsSection.locator('tbody tr[data-level="DEBUG"]:visible').count() > 0);
  assert.equal(await dialog.locator('img').count(), 0);
  assert.equal(await page.evaluate(() => window.injected), undefined);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  assert.equal(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth), true);
  const screenshotDirectory = path.resolve(source, '../../logs/logging-validation');
  await mkdir(screenshotDirectory, { recursive: true });
  await page.screenshot({ path: path.join(screenshotDirectory, 'call-trace.png'), fullPage: true });
  const downloadEvent = page.waitForEvent('download');
  await dialog.getByRole('button', { name: '导出链路 JSON' }).click();
  assert.match((await downloadEvent).suggestedFilename(), /aicc-call-trace-/);
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await page.locator('#advanced-filters > summary').click();
  await page.locator('#sipCallId').fill(sipId);
  await page.waitForFunction(() => document.querySelectorAll('#rows tr').length === 0);
  await page.getByRole('button', { name: '查看通话链路', exact: true }).click();
  await dialog.getByText('NewRockTech OM20G-4S', { exact: false }).first().waitFor();
  assert.match(await dialog.textContent(), new RegExp(callId));
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await page.locator('#history').click();
  await page.waitForFunction(() => document.querySelectorAll('#rows tr').length === 2);
  assert.match(await page.locator('#rows').textContent(), /sip bye sent/);
  await page.locator('#sipCallId').fill('ai-leg@example');
  await page.locator('#history').click();
  await page.waitForFunction(() => document.querySelectorAll('#rows tr').length === 2);
  await page.locator('#reset').click();
  await page.locator('#callId').fill('3def1cfe-52a7-4051-83a3-b7b372eed6e0');
  await page.getByRole('button', { name: '查看通话链路', exact: true }).click();
  await dialog.getByText('未找到这通电话的链路记录', { exact: false }).waitFor();
  assert.doesNotMatch(await dialog.textContent(), /NewRockTech/);
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await page.route('**/call-trace?**', route => route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: '链路日志暂时不可用' }) }));
  await page.getByRole('button', { name: '查看通话链路', exact: true }).click();
  await dialog.getByText('链路日志暂时不可用', { exact: true }).waitFor();
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  assert.deepEqual(errors, []);
  console.log('PASS: per-call entry, unchanged request ID, exact SIP lookup, device provenance, truthful BYE state, JSON export, empty/error states, literal content, 1024px layout');
} finally {
  await browser?.close();
  if (service.pid && service.exitCode === null) { const exited = once(service, 'exit'); service.kill(); await exited; }
  await rm(directory, { recursive: true, force: true });
}
