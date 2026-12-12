// Drives web/app.js in node with a fake page (no browser): node tools/webtest/run.mjs
import { $, xhrs, net, flush, state, record, advance, assert } from './harness.mjs';
const results = [];
async function t(name, fn) {
  try { await fn(); results.push(`PASS ${name}`); } catch (e) { results.push(`FAIL ${name}: ${e.stack}`); }
}
await import('../../web/app.js');
await flush();
const reply = async (x, extra = {}) => { x.respond(200, { runId: 'r', transcript: 'hi', reply: 'hello', audioUrl: '/audio/a.mp3', ...extra }); await flush(); };
const endClip = () => { $('player').fire('ended'); };

await t('starts idle with repos', async () => {
  assert.equal(state(), 'idle');
  assert.equal($('repo').value, 'r1');
});

await t('basic turn sends clientId and speaks the reply', async () => {
  await record();
  assert.equal(state(), 'sending');
  const x = xhrs.at(-1);
  assert.match(x.form.get('clientId'), /^[0-9A-Za-z_-]{1,64}$/);
  x.upload.onload();
  assert.equal(state(), 'thinking');
  await reply(x);
  assert.equal(state(), 'speaking');
  assert.equal($('stop').hidden, false);
  endClip();
  assert.equal(state(), 'idle');
  assert.equal($('stop').hidden, true);
  assert.equal($('transcript').textContent, 'You: hi');
});

await t('C3 short tap during a turn goes back to thinking', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  await record(100);
  assert.equal(state(), 'thinking');
  assert.match($('status').textContent, /Too short to send\. Thinking in r1/);
  await reply(a);
  assert.equal(state(), 'speaking');
  endClip();
});

await t('C3 a 409 on a second send goes back to the first turn', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  await record();
  const b = xhrs.at(-1);
  assert.notEqual(a, b);
  assert.equal(state(), 'sending');
  b.upload.onload();
  b.respond(409, { error: 'busy', stage: '' });
  await flush();
  assert.equal(state(), 'thinking');
  assert.match($('status').textContent, /Still working on the last one/);
  await reply(a, { reply: 'first' });
  assert.equal(state(), 'speaking');
  endClip();
});

await t('C3 an answer during recording goes to history only', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  const rows = $('history').children.length;
  $('talk').fire('pointerdown');
  await flush();
  assert.equal(state(), 'recording');
  $('player').src = '';
  await reply(a);
  assert.equal(state(), 'recording');
  assert.equal($('player').src, '');
  assert.equal($('history').children.length, rows + 1);
  advance(1000);
  $('talk').fire('pointerup');
  await flush();
  assert.equal(state(), 'sending');
  const b = xhrs.at(-1); b.upload.onload(); await reply(b); endClip();
  assert.equal(state(), 'idle');
});

await t('C4 history Play during a turn keeps thinking', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  // find a row's play button
  const row = $('history').children.find((li) => li.children[0]?.children?.[1]);
  const play = row.children[0].children[1];
  play.fire('click');
  assert.equal(state(), 'thinking');
  assert.equal($('stop').hidden, false);
  endClip();
  assert.equal(state(), 'thinking');
  assert.equal($('stop').hidden, true);
  await reply(a); endClip();
});

await t('C2 catch-up matches by clientId, not time', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  const id = a.form.get('clientId');
  net.history = () => [
    { type: 'RUN_FINISHED', timestamp: Date.now() + 99999, result: { transcript: 'other', reply: 'wrong', clientId: 'someone-else' } },
    { type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 'mine', reply: 'right', audio: 'm.mp3', clientId: id } },
  ];
  a.onerror();
  await flush();
  await flush();
  assert.equal(state(), 'speaking');
  assert.equal($('transcript').textContent, 'You: mine');
  endClip();
  net.history = () => [];
});

await t('C2 catch-up ignores answers without its clientId', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: Date.now() + 5, result: { transcript: 'x', reply: 'y' } }];
  a.onerror();
  await flush();
  await flush();
  assert.equal(state(), 'thinking');
  // the next poll finds its own line
  const id = a.form.get('clientId');
  net.history = () => [{ type: 'RUN_ERROR', timestamp: 1, code: 'claude', message: 'boom', metadata: { transcript: 't', clientId: id } }];
  await new Promise((r) => setTimeout(r, 5200));
  await flush();
  assert.equal(state(), 'error');
  assert.match($('status').textContent, /Claude failed: boom/);
  net.history = () => [];
});

await t('C5 an answer from another repo is labelled', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  $('repo').value = 'r2';
  $('repo').fire('change');
  await flush();
  await reply(a);
  assert.equal($('transcript').textContent, 'In r1. You: hi');
  endClip();
  $('repo').value = 'r1'; $('repo').fire('change'); await flush();
});

await t('C6 a row added mid-load makes history load again', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  let release;
  const before = net.calls.filter((c) => c.startsWith('/api/history')).length;
  net.history = () => new Promise((r) => { release = () => r([]); });
  $('repo').fire('change'); // reload history for r1
  await flush();
  await reply(a); endClip();
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 5, result: { transcript: 'hi', reply: 'hello', clientId: 'z' } }];
  release();
  await flush();
  const after = net.calls.filter((c) => c.startsWith('/api/history')).length;
  assert.equal(after - before, 2);
  assert.equal($('history').children.length, 1);
});

console.log(results.join('\n'));
process.exit(results.some((r) => r.startsWith('FAIL')) ? 1 : 0);
