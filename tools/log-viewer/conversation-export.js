// SPDX-License-Identifier: Apache-2.0
(() => {
  const MAX_EXPORT_BYTES = 50 * 1024 * 1024;
  const MAX_CALLS = 1000;
  const textEvents = new Set(['MODEL_CALLER_TRANSCRIPT', 'MODEL_BOT_TRANSCRIPT', 'MODEL_RESPONSE_TEXT']);
  const parse = value => { try { return JSON.parse(value); } catch { return null; } };
  const compareTime = (left, right) => {
    const milliseconds = (Date.parse(left.time) || 0) - (Date.parse(right.time) || 0);
    if (milliseconds) return milliseconds;
    const fraction = record => (String(record.time || '').match(/\.(\d+)(?:Z|[+-]\d\d:\d\d)$/)?.[1] || '').padEnd(9, '0').slice(3, 9);
    return fraction(left).localeCompare(fraction(right));
  };
  const timestamp = record => {
    const date = new Date(record.time);
    return Number.isNaN(date.valueOf()) ? '时间未知' : date.toLocaleString('zh-CN', { hour12: false }) + '.' + String(date.getMilliseconds()).padStart(3, '0');
  };
  function readable(value) {
    if (typeof value === 'string') return value;
    if (value == null) return '无';
    if (Array.isArray(value)) return value.map(readable).join('\n');
    if (typeof value !== 'object') return String(value);
    const labels = { message: '留言', callbackNumber: '回访号码', reason: '原因', summary: '摘要', queue: '队列', ok: '是否成功', code: '结果代码' };
    return Object.entries(value).filter(([key]) => key !== 'hint').map(([key, child]) => `${labels[key] || key}：${readable(child)}`).join('\n') || '无业务返回内容';
  }
  function assemble(records) {
    const messages = [], groups = new Map();
    for (const record of records) {
      if (!record.contentId || typeof record.content !== 'string') { messages.push(record); continue; }
      const key = `${record.callId}\n${record.contentId}`;
      if (!groups.has(key)) groups.set(key, new Map());
      groups.get(key).set(record.contentPart || 1, record);
    }
    for (const parts of groups.values()) {
      const ordered = [...parts].sort(([left], [right]) => left - right);
      const record = ordered[0][1];
      const isComplete = ordered.length === (record.contentParts || 1) && ordered.every(([part], index) => part === index + 1);
      messages.push({ ...record, isComplete, content: ordered.map(([, part]) => part.content).join(isComplete ? '' : '\n[缺失日志片段]\n') });
    }
    return messages.sort(compareTime);
  }
  function conversation(records) {
    const messages = assemble(records), entries = [], tools = new Map(), outputs = new Map();
    const finalTurns = new Set(messages.filter(record => record.event === 'MODEL_BOT_TRANSCRIPT').map(record => record.turn).filter(turn => turn != null));
    const finalItems = new Set(messages.filter(record => /(?:audio_transcript|output_audio_transcript|text|output_text)\.done$/.test(record.wireType || '')).map(record => record.itemId).filter(Boolean));
    function tool(record, id, name, args) {
      if (!id) return;
      if (!tools.has(id)) tools.set(id, { record, name, args, isExecuted: false });
      const current = tools.get(id);
      if (name) current.name = name;
      if (args != null) current.args = args;
      if (record.event === 'TOOL_CALL_REQUESTED') { current.isExecuted = true; current.record = record; }
    }
    for (const record of messages) {
      if (textEvents.has(record.event)) {
        if (record.event === 'MODEL_RESPONSE_TEXT' && (finalTurns.has(record.turn ?? record.providerTurn) || finalItems.has(record.itemId))) continue;
        const label = record.event === 'MODEL_CALLER_TRANSCRIPT' ? '用户' : record.event === 'MODEL_RESPONSE_TEXT' ? '模型（未完成片段）' : record.isMuted ? '模型（未播放）' : '模型';
        if ((record.isFinal !== false || record.event === 'MODEL_RESPONSE_TEXT') && typeof record.content === 'string') entries.push({ record, label, text: (record.isComplete === false ? '[日志片段不完整]\n' : '') + record.content });
      }
      if (record.isComplete === false && !textEvents.has(record.event)) {
        entries.push({ record, label: '日志不完整', text: '工具或消息内容缺少片段，无法完整还原。' });
        continue;
      }
      if (record.event === 'TOOL_CALL_REQUESTED') tool(record, record.toolCallId, record.tool);
      if (record.event === 'TOOL_CALL_HANDLED' && !outputs.has(record.toolCallId)) outputs.set(record.toolCallId, { record, value: record.isGuardRefusal ? '执行被拒绝' : record.isOk === true ? '执行成功' : record.isOk === false ? '执行未成功' : '执行状态未知' });
      if (record.event === 'MODEL_TOOL_ARGUMENTS') tool(record, record.toolCallId, record.toolName, record.content);
      const payload = parse(record.content);
      if (!payload || typeof payload !== 'object') continue;
      if (record.wireType === 'response.function_call_arguments.done' && payload.arguments != null) tool(record, payload.call_id, payload.name, payload.arguments);
      const candidates = [payload.item, ...(Array.isArray(payload.items) ? payload.items : []), ...(Array.isArray(payload.response?.output) ? payload.response.output : [])];
      for (const candidate of candidates) {
        if (!candidate || typeof candidate !== 'object') continue;
        if (candidate.type === 'function_call' && candidate.arguments != null) tool(record, candidate.call_id, candidate.name, candidate.arguments);
        if (record.event === 'MODEL_MESSAGE_SENDING' && record.wireType === 'conversation.item.create' && (candidate.type === 'function_call_output' || candidate.role === 'tool')) {
          const value = candidate.output ?? candidate.content?.map(part => part.text || '').join('\n');
          outputs.set(candidate.call_id, { record, value: parse(value) ?? value });
        }
      }
    }
    for (const [id, invocation] of tools) {
      entries.push({ record: invocation.record, label: `${invocation.isExecuted ? '工具调用' : '模型工具请求（未确认执行）'}：${invocation.name || '未知工具'}`, text: invocation.args == null ? '参数未记录' : readable(parse(invocation.args) ?? invocation.args) });
      const output = outputs.get(id);
      if (output) entries.push({ record: output.record, label: `工具结果：${invocation.name || '未知工具'}`, text: readable(output.value) });
      else entries.push({ record: invocation.record, label: `工具结果：${invocation.name || '未知工具'}`, text: '未找到执行结果，不能确认成功。' });
    }
    for (const [id, output] of outputs) {
      if (!tools.has(id)) entries.push({ record: output.record, label: '工具结果（缺少调用记录）', text: readable(output.value) });
    }
    entries.sort((left, right) => compareTime(left.record, right.record));
    return entries.map(entry => `[${timestamp(entry.record)}] ${entry.label}\n${entry.text}`).join('\n\n');
  }
  function buildTranscript(records, callIds, filters, skippedLines = 0) {
    const calls = new Map([...callIds].sort().map(callId => [callId, []]));
    for (const record of records) calls.get(record.callId)?.push(record);
    const sections = ['模型对话记录', `导出时间：${new Date().toISOString()}`, `筛选条件（用于定位通话，以下补齐整通对话）：${filters || '全部'}`, `通话数：${calls.size}`, '时间使用浏览器本地时区。模型文本不代表已完整播放，工具请求不代表执行成功。'];
    if (skippedLines) sections.push(`注意：扫描中跳过 ${skippedLines} 条超长日志，导出可能不完整，请核对原始文件。`);
    for (const [callId, lines] of calls) sections.push(`${'='.repeat(64)}\n通话 ID：${callId}\n${'='.repeat(64)}\n\n${conversation(lines) || '未找到用户、模型或工具对话记录。'}`);
    return sections.join('\n\n') + '\n';
  }
  function attach({ getParams, notice }) {
    const button = document.getElementById('export-conversation');
    const status = document.getElementById('export-status');
    let activeRequest;
    async function scan(params, request, visit, label) {
      let cursor, scannedBytes = 0, skippedLines = 0;
      do {
        if (request.signal.aborted) throw new DOMException('Export cancelled', 'AbortError');
        if (cursor) params.set('cursor', cursor); else params.delete('cursor');
        params.set('limit', '500');
        const response = await fetch('./history?' + params, { signal: request.signal, cache: 'no-store' });
        if (!response.ok) throw new Error(response.status === 400 ? '日志文件已变化或筛选条件无效，请重新导出。' : `历史读取失败（HTTP ${response.status}），请检查登录状态及独立日志服务。`);
        const page = await response.json();
        if (request.signal.aborted) throw new DOMException('Export cancelled', 'AbortError');
        for (const record of page.records) visit(record);
        cursor = page.nextCursor; scannedBytes += page.scannedBytes; skippedLines += page.skippedLines;
        status.textContent = `${label} · 已扫描 ${(scannedBytes / 1024 / 1024).toFixed(1)} MiB`;
      } while (cursor);
      return skippedLines;
    }
    button.onclick = async () => {
      if (activeRequest) { activeRequest.abort(); return; }
      const request = new AbortController(); activeRequest = request;
      button.textContent = '取消导出'; status.textContent = '正在定位通话…';
      try {
        const params = getParams(), callIds = new Set();
        const labels = { group: '分类', text: '全文', event: '事件关键词', events: '所选事件', callId: '通话 ID', requestId: '请求 ID', channelId: '通道 ID', level: '级别', from: '开始时间', to: '结束时间' };
        const filterText = [...params].map(([key, value]) => `${labels[key] || key}：${value}`).join('；');
        let skippedLines = await scan(params, request, record => {
          if (typeof record.callId === 'string' && record.callId.trim()) callIds.add(record.callId);
          if (callIds.size > MAX_CALLS) throw new Error('匹配通话超过 1000 通，请缩小时间或事件筛选范围后导出。');
        }, '正在定位通话');
        if (!callIds.size) { status.textContent = '当前筛选未匹配到通话，未生成文件。'; return; }
        const records = [], encoder = new TextEncoder();
        let retainedBytes = 0;
        const conversationParams = new URLSearchParams({ group: 'ai' });
        if (callIds.size === 1) conversationParams.set('callId', [...callIds][0]);
        skippedLines += await scan(conversationParams, request, record => {
          if (!callIds.has(record.callId)) return;
          if (!textEvents.has(record.event) && !['MODEL_TOOL_ARGUMENTS', 'TOOL_CALL_REQUESTED', 'TOOL_CALL_HANDLED'].includes(record.event) && !(record.event === 'MODEL_MESSAGE_SENDING' && record.wireType === 'conversation.item.create') && !(record.event === 'MODEL_MESSAGE_RECEIVED' && ['response.function_call_arguments.done', 'response.output_item.done', 'conversation.item.added', 'conversation.item.created', 'response.audio_transcript.done', 'response.output_audio_transcript.done', 'response.text.done', 'response.output_text.done'].includes(record.wireType))) return;
          retainedBytes += encoder.encode(JSON.stringify(record)).length;
          if (retainedBytes > MAX_EXPORT_BYTES) throw new Error('对话数据超过 50 MiB，请缩小筛选范围；本次未生成不完整文件。');
          records.push(record);
        }, `正在补齐 ${callIds.size} 通完整对话`);
        const transcript = buildTranscript(records.reverse(), callIds, filterText, skippedLines);
        if (request.signal.aborted) return;
        const url = URL.createObjectURL(new Blob(['\ufeff', transcript], { type: 'text/plain;charset=utf-8' }));
        const link = document.createElement('a'); link.href = url; link.download = `aicc-conversations-${new Date().toISOString().replace(/[:.]/g, '-')}.txt`;
        document.body.append(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
        status.textContent = `已导出 ${callIds.size} 通对话（TXT）`;
        if (skippedLines) notice('扫描跳过了超长日志，导出文件中已标注不完整警告。');
      } catch (error) {
        status.textContent = request.signal.aborted ? '已取消导出，未生成文件。' : '导出失败，未生成文件。';
        if (!request.signal.aborted) notice(error.message);
      } finally {
        if (activeRequest === request) activeRequest = null;
        button.textContent = '导出对话 TXT';
      }
    };
    const cancel = () => { if (activeRequest) activeRequest.abort(); else status.textContent = ''; };
    window.addEventListener('beforeunload', cancel);
    return { cancel };
  }
  globalThis.AiccConversationExport = { attach, buildTranscript };
})();
