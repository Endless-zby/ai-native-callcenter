// SPDX-License-Identifier: Apache-2.0
(() => {
  let dialog, heading, body, activeRequest, result, download;
  const paragraph = text => { const node = document.createElement('p'); node.textContent = text; return node; };
  const time = value => {
    const date = new Date(value);
    return Number.isNaN(date.valueOf()) ? '未记录时间' : date.toLocaleString('zh-CN', { hour12: false }) + '.' + String(date.getMilliseconds()).padStart(3, '0');
  };
  function initialize() {
    if (dialog) return;
    dialog = document.createElement('dialog'); dialog.className = 'trace-dialog'; dialog.setAttribute('aria-label', '通话链路');
    const head = document.createElement('div'); head.className = 'dialog-head';
    heading = document.createElement('strong');
    const refresh = document.createElement('button'); refresh.textContent = '刷新链路'; refresh.onclick = () => load(dialog.dataset.identifier);
    download = document.createElement('button'); download.textContent = '导出链路 JSON'; download.disabled = true;
    download.onclick = () => {
      if (!result) return;
      const url = URL.createObjectURL(new Blob([JSON.stringify(result, null, 2)], { type: 'application/json;charset=utf-8' }));
      const link = document.createElement('a'); link.href = url; link.download = `aicc-call-trace-${result.callId}.json`;
      document.body.append(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
    };
    const close = document.createElement('button'); close.textContent = '关闭'; close.onclick = () => dialog.close();
    head.append(heading, refresh, download, close); body = document.createElement('div'); body.className = 'trace-body'; body.setAttribute('role', 'status');
    dialog.append(head, body); dialog.addEventListener('close', () => { activeRequest?.abort(); result = null; }); document.body.append(dialog);
  }
  function render(data) {
    body.replaceChildren();
    const facts = document.createElement('dl'); facts.className = 'trace-facts';
    for (const [label, value] of [
      ['主叫', data.callerNumber], ['被叫', data.calleeNumber], ['通话 ID', data.callId],
      ['来电侧 SIP Call-ID', data.device.sipCallId], ['设备标识（User-Agent）', data.device.userAgent],
      ['实际来电来源', data.device.sourceAddress], ['设备宣告地址（Contact）', data.device.contact],
    ]) {
      const term = document.createElement('dt'); term.textContent = label;
      const description = document.createElement('dd'); description.textContent = value || '未记录'; facts.append(term, description);
    }
    if (data.device.evidence) facts.append(paragraph(`设备标识来源：${data.device.evidence.logFile} · 条目 ${data.device.evidence.line}`));
    body.append(facts, paragraph('AI → FreeSWITCH BYE：' + (data.summary.appByeSent ? '已记录本地发送' : '未记录')),
      paragraph('FreeSWITCH → 来电侧 BYE：' + (data.summary.callerByeCaptured ? `已捕获 ${data.summary.callerByeAttempts} 次发送` : data.summary.switchByeRequested ? '交换机日志记录发送动作，实际目的地址未记录' : '未记录')),
      paragraph(data.summary.confirmation));
    if (data.summary.callerByeDestinations?.length) body.append(paragraph('来电侧 BYE 实际目的 IP／端口：' + data.summary.callerByeDestinations.join('、')));
    const note = paragraph('按时间排列当前可关联的记录；缺失日志、设备信息和回包不会被推测为成功。时间使用浏览器本地时区。'); note.className = 'hint'; body.append(note);
    for (const warning of data.warnings) { const node = paragraph(warning); node.className = 'notice'; body.append(node); }
    if (!data.events.length) { body.append(paragraph('未找到这通电话的链路记录，请检查 ID、日志保留范围和日志来源。')); return; }
    const table = document.createElement('table'); table.className = 'trace-table';
    const head = document.createElement('thead'), titles = document.createElement('tr');
    for (const text of ['时间', '实际链路事件', '证据来源']) { const cell = document.createElement('th'); cell.textContent = text; titles.append(cell); }
    head.append(titles); const rows = document.createElement('tbody');
    for (const event of data.events) {
      const row = document.createElement('tr');
      const stamp = document.createElement('td'); stamp.textContent = time(event.time); stamp.title = event.time;
      const content = document.createElement('td'); content.textContent = event.description;
      const evidence = document.createElement('td'), details = document.createElement('details'), summary = document.createElement('summary');
      summary.textContent = `${event.source} · ${event.logFile} · ${event.logFile.endsWith('.sip.json') ? '条目' : '行'} ${event.line}`;
      const raw = document.createElement('pre'); raw.textContent = JSON.stringify(event.record, null, 2); details.append(summary, raw); evidence.append(details);
      row.append(stamp, content, evidence); rows.append(row);
    }
    table.append(head, rows); body.append(table);
    const fsLogs = Array.isArray(data.fsLogs) ? data.fsLogs : [];
    const fsSection = document.createElement('details');
    fsSection.className = 'fs-log-section';
    fsSection.open = true;
    const fsSummary = document.createElement('summary');
    fsSummary.textContent = `FreeSWITCH 原始日志（按 channelId 关联，${fsLogs.length} 条）`;
    fsSection.append(fsSummary);
    if (!fsLogs.length) {
      fsSection.append(paragraph('未找到匹配当前通话 channelId 的 FreeSWITCH 日志。'));
    } else {
      const fsHint = paragraph('来自 FreeSWITCH 原始日志；按当前链路的 channelId 精确匹配，包含 AUDIO RTP 等媒体行。');
      fsHint.className = 'hint';
      const controls = document.createElement('div');
      controls.className = 'fs-log-controls';
      const levelLabel = document.createElement('span');
      levelLabel.className = 'hint';
      levelLabel.textContent = '显示级别';
      controls.append(levelLabel);
      const levelOrder = ['DEBUG', 'INFO', 'NOTICE', 'WARNING', 'ERR', 'CRIT'];
      const levels = [...new Set(fsLogs.map(entry => entry.level || 'UNKNOWN'))]
        .sort((a, b) => {
          const ai = levelOrder.indexOf(a); const bi = levelOrder.indexOf(b);
          return (ai < 0 ? levelOrder.length : ai) - (bi < 0 ? levelOrder.length : bi) || a.localeCompare(b);
        });
      const levelBoxes = new Map();
      for (const level of levels) {
        const label = document.createElement('label');
        const box = document.createElement('input');
        box.type = 'checkbox'; box.value = level; box.checked = level !== 'DEBUG';
        label.append(box, document.createTextNode(level));
        controls.append(label);
        levelBoxes.set(level, box);
      }
      const visibleCount = document.createElement('span');
      visibleCount.className = 'hint fs-log-count';
      controls.append(visibleCount);
      const scroll = document.createElement('div');
      scroll.className = 'fs-log-scroll';
      const fsTable = document.createElement('table');
      fsTable.className = 'fs-log-table';
      const fsHead = document.createElement('thead');
      const fsTitle = document.createElement('tr');
      for (const text of ['时间', '级别', '通道 / 文件行', '说明', 'FreeSWITCH 日志']) {
        const cell = document.createElement('th'); cell.textContent = text; fsTitle.append(cell);
      }
      fsHead.append(fsTitle);
      const fsBody = document.createElement('tbody');
      for (const entry of fsLogs) {
        const row = document.createElement('tr');
        row.dataset.level = entry.level || 'UNKNOWN';
        const stamp = document.createElement('td');
        stamp.textContent = time(entry.time); stamp.title = entry.time || '';
        const level = document.createElement('td');
        level.textContent = entry.level || '—';
        const source = document.createElement('td');
        const channel = document.createElement('div');
        channel.textContent = entry.channelId || '未记录通道';
        const location = document.createElement('div');
        location.className = 'hint';
        location.textContent = `${entry.logFile || '未记录文件'} · 行 ${entry.line ?? '?'}`;
        source.append(channel, location);
        const description = document.createElement('td');
        description.textContent = entry.description || '';
        const message = document.createElement('td');
        message.textContent = entry.message || '';
        row.append(stamp, level, source, description, message);
        fsBody.append(row);
      }
      fsTable.append(fsHead, fsBody);
      scroll.append(fsTable);
      const applyFilter = () => {
        let visible = 0;
        for (const row of fsBody.querySelectorAll('tr')) {
          const box = levelBoxes.get(row.dataset.level);
          row.hidden = !box || !box.checked;
          if (!row.hidden) visible++;
        }
        visibleCount.textContent = `显示 ${visible} / ${fsLogs.length} 条`;
      };
      for (const box of levelBoxes.values()) box.addEventListener('change', applyFilter);
      applyFilter();
      fsSection.append(fsHint, controls, scroll);
    }
    body.append(fsSection);
  }
  async function load(identifier) {
    activeRequest?.abort(); const request = new AbortController(); activeRequest = request; result = null; download.disabled = true;
    body.replaceChildren(paragraph('正在读取此通电话的完整保留日志并关联 SIP 支路…'));
    if (location.protocol === 'file:') { body.replaceChildren(paragraph('离线导入不能读取服务器完整链路，请通过服务器日志查看器打开。')); return; }
    try {
      const response = await fetch('./call-trace?' + new URLSearchParams({ callId: identifier }), { signal: request.signal, cache: 'no-store' });
      if (response.status === 401 || response.status === 403) throw new Error('日志查看器登录已失效，请刷新页面并重新登录。');
      if (response.status === 404) throw new Error('独立日志服务尚未支持通话链路，请更新查看器服务。');
      const data = await response.json();
      if (!response.ok) throw new Error(data.error?.message || data.error || '通话链路读取失败，请稍后重试。');
      if (request.signal.aborted) return;
      if (!Array.isArray(data.events) || !data.device || !data.summary || !Array.isArray(data.warnings)) throw new Error('通话链路返回格式异常。');
      render(data); result = data; download.disabled = false; heading.textContent = '通话链路 · ' + data.callId;
    } catch (error) {
      if (!request.signal.aborted) body.replaceChildren(paragraph(error.message));
    }
  }
  function open(identifier) {
    initialize(); dialog.dataset.identifier = identifier; heading.textContent = '通话链路 · ' + identifier;
    if (!dialog.open) dialog.showModal();
    load(identifier);
  }
  function button(record) {
    if (typeof record.callId !== 'string' || !record.callId) return null;
    const node = document.createElement('button'); node.className = 'id-button trace-entry'; node.textContent = '链路'; node.title = '查看通话链路';
    node.setAttribute('aria-label', '查看通话链路 ' + record.callId); node.onclick = () => open(record.callId); return node;
  }
  globalThis.AiccCallTrace = { open, button };
})();
