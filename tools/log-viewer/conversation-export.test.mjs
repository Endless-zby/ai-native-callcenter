// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';

const script = await readFile(new URL('./conversation-export.js', import.meta.url), 'utf8');
const sandbox = vm.createContext({});
vm.runInContext(script, sandbox);
const { buildTranscript } = sandbox.AiccConversationExport;
const record = (event, content, extra = {}) => ({ time: '2026-12-03T09:00:00Z', callId: 'call-a', event, content, ...extra });
const wire = (payload, extra = {}) => record('MODEL_MESSAGE_RECEIVED', JSON.stringify(payload), { contentFormat: 'JSON', ...extra });

test('groups calls and keeps repeated utterances in chronological order without prompts', () => {
  const transcript = buildTranscript([
    record('MODEL_BOT_TRANSCRIPT', '回答甲', { time: '2026-12-03T09:00:02Z' }),
    record('MODEL_CALLER_TRANSCRIPT', '问题甲'),
    record('MODEL_CALLER_TRANSCRIPT', '问题甲', { time: '2026-12-03T09:00:01Z' }),
    record('MODEL_BOT_TRANSCRIPT', '回答乙', { callId: 'call-b' }),
    wire({ session: { instructions: 'DO_NOT_EXPORT_PROMPT' } }, { event: 'MODEL_MESSAGE_SENDING', wireType: 'session.update' }),
  ], new Set(['call-b', 'call-a']), 'event=MODEL_BOT_TRANSCRIPT');
  assert.equal(transcript.match(/通话 ID：call-a/g).length, 1);
  assert.equal(transcript.match(/问题甲/g).length, 2);
  assert.ok(transcript.indexOf('问题甲') < transcript.indexOf('回答甲'));
  assert.ok(transcript.indexOf('回答甲') < transcript.indexOf('通话 ID：call-b'));
  assert.doesNotMatch(transcript, /DO_NOT_EXPORT_PROMPT/);
});

test('assembles long reordered and duplicate parts without truncation', () => {
  const content = '完整中文\n'.repeat(12000);
  const first = record('MODEL_BOT_TRANSCRIPT', content.slice(0, 18000), { contentId: 'long', contentPart: 1, contentParts: 2 });
  const second = { ...first, contentPart: 2, content: content.slice(18000) };
  const transcript = buildTranscript([second, first, second], new Set(['call-a']));
  assert.ok(transcript.includes(content));
  assert.equal(transcript.match(/完整中文/g).length, 12000);
});

test('retains nanosecond ordering within the same millisecond across speakers and tools', () => {
  const transcript = buildTranscript([
    record('MODEL_BOT_TRANSCRIPT', '操作后回答', { time: '2026-12-03T09:00:00.000900000Z' }),
    record('TOOL_CALL_REQUESTED', undefined, { time: '2026-12-03T09:00:00.000200000Z', toolCallId: 'ordered', tool: 'take_message' }),
    record('MODEL_CALLER_TRANSCRIPT', '操作前提问', { time: '2026-12-03T09:00:00.000100000Z' }),
  ], new Set(['call-a']));
  assert.ok(transcript.indexOf('操作前提问') < transcript.indexOf('工具调用：take_message'));
  assert.ok(transcript.indexOf('工具调用：take_message') < transcript.indexOf('操作后回答'));
});

test('joins realtime tool request, arguments, result and execution by tool call ID', () => {
  const args = JSON.stringify({ message: '1220房，两瓶水' });
  const transcript = buildTranscript([
    wire({ type: 'response.function_call_arguments.done', call_id: 'tool-1', name: 'take_message', arguments: args }, { wireType: 'response.function_call_arguments.done' }),
    record('TOOL_CALL_REQUESTED', undefined, { toolCallId: 'tool-1', tool: 'take_message' }),
    wire({ item: { type: 'function_call', call_id: 'tool-1', name: 'take_message', arguments: args } }, { wireType: 'response.output_item.done' }),
    wire({ item: { type: 'function_call_output', call_id: 'tool-1', output: JSON.stringify({ ok: '0', code: 'SAVE_FAILED', hint: 'INTERNAL_CUE' }) } }, { event: 'MODEL_MESSAGE_SENDING', wireType: 'conversation.item.create' }),
    record('TOOL_CALL_HANDLED', undefined, { toolCallId: 'tool-1', tool: 'take_message', isOk: false }),
  ], new Set(['call-a']));
  assert.equal(transcript.match(/工具调用：take_message/g).length, 1);
  assert.equal(transcript.match(/工具结果：take_message/g).length, 1);
  assert.match(transcript, /留言：1220房，两瓶水/);
  assert.match(transcript, /SAVE_FAILED/);
  assert.doesNotMatch(transcript, /INTERNAL_CUE/);
});

test('reads Doubao arguments and batched tool output', () => {
  const transcript = buildTranscript([
    record('MODEL_TOOL_ARGUMENTS', '{"message":"报修空调"}', { toolCallId: 'tool-2', toolName: 'take_message' }),
    record('TOOL_CALL_REQUESTED', undefined, { toolCallId: 'tool-2', tool: 'take_message' }),
    wire({ items: [{ call_id: 'tool-2', role: 'tool', content: [{ type: 'input_text', text: '{"ok":"1"}' }] }] }, { event: 'MODEL_MESSAGE_SENDING', wireType: 'conversation.item.create' }),
  ], new Set(['call-a']));
  assert.match(transcript, /报修空调/);
  assert.match(transcript, /是否成功：1/);
});

test('preserves unfinished speech and marks muted output and missing content', () => {
  const transcript = buildTranscript([
    record('MODEL_RESPONSE_TEXT', '尚未说完', { isFinal: false, itemId: 'unfinished' }),
    record('MODEL_BOT_TRANSCRIPT', '未播出的回答', { isMuted: true }),
    record('MODEL_CALLER_TRANSCRIPT', '后半段', { contentId: 'incomplete', contentPart: 2, contentParts: 2 }),
    record('MODEL_TOOL_ARGUMENTS', '{', { contentId: 'missing-tool', contentPart: 1, contentParts: 2 }),
  ], new Set(['call-a']), '', 1);
  assert.match(transcript, /模型（未完成片段）\n尚未说完/);
  assert.match(transcript, /模型（未播放）/);
  assert.match(transcript, /日志不完整/);
  assert.match(transcript, /导出可能不完整/);
});

test('does not repeat partial text when a final transcript exists for its item', () => {
  const transcript = buildTranscript([
    record('MODEL_RESPONSE_TEXT', '不应重复', { isFinal: false, itemId: 'item-1' }),
    wire({ transcript: '完整回答' }, { itemId: 'item-1', wireType: 'response.audio_transcript.done' }),
    record('MODEL_BOT_TRANSCRIPT', '完整回答'),
  ], new Set(['call-a']));
  assert.doesNotMatch(transcript, /不应重复/);
  assert.equal(transcript.match(/完整回答/g).length, 1);
});

test('does not turn a provider tool request into successful execution', () => {
  const transcript = buildTranscript([
    wire({ call_id: 'cancelled', name: 'take_message', arguments: '{"message":"送拖鞋"}' }, { wireType: 'response.function_call_arguments.done' }),
  ], new Set(['call-a']));
  assert.match(transcript, /模型工具请求（未确认执行）/);
  assert.match(transcript, /未找到执行结果，不能确认成功/);
  assert.doesNotMatch(transcript, /\n执行成功/);
});
