// SPDX-License-Identifier: Apache-2.0
(() => {
  const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
  function isCallback(record) {
    if (!uuid.test(record.callId || '')) return false;
    if (record.tool === 'take_message' || record.toolName === 'take_message' || record.msg === 'message taken') return true;
    if (typeof record.content !== 'string' || record.contentFormat !== 'JSON') return false;
    try {
      const payload = JSON.parse(record.content);
      const candidates = [payload, payload.item, ...(Array.isArray(payload.items) ? payload.items : []), ...(Array.isArray(payload.response?.output) ? payload.response.output : [])];
      return candidates.some(item => item && item.name === 'take_message' && (item.type === 'function_call' || /function_call_arguments/.test(record.wireType || '')));
    } catch { return false; }
  }
  let dialog, body, heading, activeRequest;
  function initialize() {
    if (dialog) return;
    dialog = document.createElement('dialog'); dialog.setAttribute('aria-label', '回访任务详情');
    const head = document.createElement('div'); head.className = 'dialog-head';
    heading = document.createElement('strong');
    const refresh = document.createElement('button'); refresh.textContent = '刷新任务';
    refresh.onclick = () => load(dialog.dataset.callId);
    const close = document.createElement('button'); close.textContent = '关闭'; close.onclick = () => dialog.close();
    head.append(heading, refresh, close); body = document.createElement('div'); body.style.padding = '16px';
    dialog.append(head, body); dialog.addEventListener('close', () => activeRequest?.abort()); document.body.append(dialog);
  }
  function paragraph(text) { const node = document.createElement('p'); node.textContent = text; return node; }
  async function load(callId) {
    activeRequest?.abort(); const request = new AbortController(); activeRequest = request;
    body.replaceChildren(paragraph('正在读取当前回访任务…'));
    if (location.protocol === 'file:') { body.replaceChildren(paragraph('离线导入不能读取当前回访任务，请通过服务器日志查看器打开。')); return; }
    try {
      const response = await fetch('./callback-tasks?' + new URLSearchParams({ callId }), { signal: request.signal, cache: 'no-store' });
      if (response.status === 401 || response.status === 403) throw new Error('日志查看器登录已失效，请刷新页面并重新登录。');
      if (response.status === 404) throw new Error('服务器尚未支持回访任务查询，请更新独立日志服务。');
      const result = await response.json();
      if (request.signal.aborted) return;
      if (!response.ok) throw new Error(result.error?.message || result.error || '回访任务读取失败，请稍后重试。');
      if (!Array.isArray(result.items)) throw new Error('回访任务返回格式异常，请稍后重试。');
      body.replaceChildren(paragraph('以下为此通电话关联的当前回访任务。模型调用工具不代表任务已成功创建。'));
      if (!result.items.length) body.append(paragraph('当前未找到此通电话的回访任务。可能尚未保存、创建失败，或该工具调用被拒绝。'));
      const statuses = { OPEN: '待处理', CLAIMED: '处理中', DONE: '已完成', DISMISSED: '已忽略' };
      for (const task of result.items) {
        const section = document.createElement('section'); section.className = 'card'; section.style.cssText = 'padding:16px;margin-top:12px;overflow-wrap:anywhere';
        for (const [label, value] of [ ['任务 ID', task.id], ['通话 ID', task.callId], ['回访号码', task.phoneNumber], ['当前状态', statuses[task.status] ? `${statuses[task.status]}（${task.status}）` : task.status], ['创建时间', task.createdAt], ['处理人', task.handledByName || task.handledBy], ['处理时间', task.handledAt], ['队列 ID', task.queueId], ['最近回拨通话 ID', task.lastAttemptCallId], ['最近回拨时间', task.lastAttemptAt], ['最近回拨结果', task.lastAttemptStatus] ]) {
          const row = paragraph(label + '：' + (value || '—')); section.append(row);
        }
        const message = document.createElement('pre'); message.style.padding = '0'; message.textContent = '回访留言\n' + (task.message || '—'); section.append(message); body.append(section);
      }
      if (result.hasMore) body.append(paragraph('任务超过本次显示上限，请到业务系统查看完整列表。'));
    } catch (error) {
      if (!request.signal.aborted) body.replaceChildren(paragraph(error.message));
    }
  }
  function cell(record) {
    const td = document.createElement('td');
    if (!isCallback(record)) { td.textContent = '—'; return td; }
    const button = document.createElement('button'); button.className = 'id-button'; button.textContent = '查看回访任务';
    button.onclick = () => { initialize(); dialog.dataset.callId = record.callId; heading.textContent = '回访任务 · ' + record.callId; dialog.showModal(); load(record.callId); };
    td.append(button); return td;
  }
  globalThis.AiccCallbacks = { cell, isCallback };
})();
