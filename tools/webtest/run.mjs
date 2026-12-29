// Drives web/app.js in node with a fake page (no browser): node tools/webtest/run.mjs
import { $, xhrs, net, flush, state, record, advance, assert, sources, plays, revoked, store, timing, infos, media, fireWindow } from './harness.mjs';
import { recorded, parseSSE } from './golden.mjs';
const results = [];
async function t(name, fn) {
  try { await fn(); results.push(`PASS ${name}`); } catch (e) { results.push(`FAIL ${name}: ${e.stack}`); }
}
// Timing is on from page load, so the app-ready mark (once per load) is
// taken; the timing flows below turn it off and on as they need.
store.timing = 'on';
await import('../../web/app.js');
await flush();
delete store.timing; // the flows before the timing block run as users have it: off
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

for (const [error, want] of [
  ['unknown host', 'Open the app at 127.0.0.1, localhost or its ts.net name'],
  ['not allowed: allowed_logins is empty on the server', 'Add your Tailscale login to allowed_logins on the server, or open the app straight at 127.0.0.1 with no proxy'],
  ['cross-site request refused', 'Open the app from its own address'],
  ['not allowed', 'This Tailscale login is not allowed'],
]) {
  await t(`a 403 "${error}" shows its own text`, async () => {
    await record();
    const a = xhrs.at(-1); a.upload.onload();
    a.respond(403, { error });
    await flush();
    assert.equal(state(), 'error');
    assert.equal($('status').textContent, want);
  });
}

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

await t('T10 a lost upload found in history still names a silent mic', async () => {
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  const id = a.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1,
    result: { transcript: '', reply: "I didn't catch that. Try again?", audio: 'n.wav', note: 'no speech', maxVolumeDb: -91, clientId: id } }];
  try {
    a.onerror();
    await flush();
    await flush();
    assert.match($('note').textContent, /^Your mic "Fake Mic" sent only silence\./);
  } finally {
    if (state() === 'speaking') endClip();
    net.history = () => [];
  }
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


// ---------- mic and Space bar (F1, F3, F4, F6) ----------
const SILENT = { transcript: '', reply: "I didn't catch that. Try again?", note: 'no speech' };
const space = (extra = {}) => ({ code: 'Space', key: ' ', target: $('talk'), ...extra });
// sendDone answers the last turn and plays its reply to the end.
const sendDone = async (extra = {}) => { const x = xhrs.at(-1); x.upload.onload(); await reply(x, extra); endClip(); };

await t('F1 mic still opening: status says so; release before it opens sends nothing and says why', async () => {
  const n = xhrs.length;
  media.hold = true;
  let opening, released;
  try {
    $('talk').fire('pointerdown');
    await flush();
    opening = [state(), $('status').textContent];
    advance(3000);
    $('talk').fire('pointerup');
    await flush();
    released = $('status').textContent;
  } finally {
    // A held mic or a press left behind would stall every later flow.
    $('talk').fire('pointercancel');
    media.hold = false;
    media.open();
    await flush();
  }
  assert.deepEqual(opening, ['idle', 'Opening microphone…']);
  assert.equal(released, 'Hold to talk', 'B2: no "Opening" text once released');
  assert.equal(xhrs.length, n);
  assert.ok(media.allStopped(), 'the late mic is closed');
  assert.equal(state(), 'idle');
  assert.equal($('status').textContent, 'Released before the mic opened. Hold until "Recording" shows.');
});

await t('F3/F4 an all-zero memo logs mic, recording and level, and names the mic', async () => {
  infos.length = 0;
  media.label = 'BlackHole 2ch (Virtual)';
  try {
    media.hold = true;
    $('talk').fire('pointerdown');
    await flush();
    advance(700); // the mic takes 700 ms to open
    media.hold = false;
    media.open();
    await flush();
    advance(1000);
    $('talk').fire('pointerup');
    await flush();
    const x = xhrs.at(-1);
    x.upload.onload();
    await reply(x, { ...SILENT, maxVolumeDb: -91 });
    assert.equal($('note').hidden, false);
    assert.equal($('note').textContent,
      `Your mic "BlackHole 2ch (Virtual)" sent only silence. Choose another mic in the browser's site settings.`);
    const mic = infos.find((a) => a[0] === 'mic');
    assert.deepEqual(mic, ['mic', { label: 'BlackHole 2ch (Virtual)', openMs: 700, muted: false, sampleRate: 48000, channelCount: 1 }]);
    assert.ok(infos.some((a) => a[0] === 'recording' && a[1].bytes === 100 && a[1].type === 'audio/mp4' && a[1].ms === 1000),
      'recording logged');
    assert.ok(infos.some((a) => a[0] === 'level' && a[1] === x.form.get('clientId') && a[2] === -91 && a[3] === 'no speech'),
      'level logged');
    assert.ok(media.allStopped(), 'mic closed after the recording');
  } finally {
    media.hold = false;
    media.open();
    media.label = 'Fake Mic';
    if (state() === 'speaking') endClip();
  }
});

await t('F4 a quiet room (-50 dB) is no speech but no mic warning', async () => {
  await record();
  await sendDone({ ...SILENT, maxVolumeDb: -50 });
  assert.equal($('note').hidden, true);
  assert.equal($('note').textContent, '');
});

await t('F4 the exact limit (-90 dB) still warns; a reply with speech never does', async () => {
  await record();
  await sendDone({ ...SILENT, maxVolumeDb: -90 });
  assert.match($('note').textContent, /^Your mic "Fake Mic" sent only silence\./);
  await record();
  await sendDone({ maxVolumeDb: -91 }); // a typed or odd turn: no 'no speech' note
  assert.equal($('note').hidden, true);
});

await t('F6 hold Space records and sends one turn', async () => {
  const n = xhrs.length;
  const down = space();
  document.fire('keydown', down);
  await flush();
  assert.equal(down.prevented, true);
  assert.equal(state(), 'recording');
  advance(1000);
  const up = space();
  document.fire('keyup', up);
  await flush();
  assert.equal(up.prevented, true);
  assert.equal(xhrs.length, n + 1);
  assert.equal(state(), 'sending');
  await sendDone();
  assert.equal(state(), 'idle');
});

await t('F6 a Space event with only key " " (no code) works too', async () => {
  const n = xhrs.length;
  document.fire('keydown', { key: ' ', target: $('talk') });
  await flush();
  assert.equal(state(), 'recording');
  advance(1000);
  document.fire('keyup', { key: ' ', target: $('talk') });
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
});

await t('F6 key repeat while Space is held opens the mic only once', async () => {
  const asks = media.asks;
  document.fire('keydown', space());
  await flush();
  document.fire('keydown', space({ repeat: true }));
  document.fire('keydown', space()); // no repeat flag, still held
  await flush();
  assert.equal(media.asks, asks + 1);
  advance(1000);
  document.fire('keyup', space());
  await flush();
  await sendDone();
});

await t('F6 Space in the repo picker or another field is left alone', async () => {
  const asks = media.asks;
  for (const tagName of ['SELECT', 'INPUT', 'TEXTAREA']) {
    const ev = space({ target: { tagName } });
    document.fire('keydown', ev);
    await flush();
    assert.equal(ev.prevented, undefined, tagName);
    document.fire('keyup', space({ target: { tagName } }));
  }
  for (const extra of [{ metaKey: true }, { ctrlKey: true }, { altKey: true }, { target: { isContentEditable: true } }]) {
    const ev = space(extra);
    document.fire('keydown', ev);
    await flush();
    assert.equal(ev.prevented, undefined, JSON.stringify(extra));
  }
  const other = { code: 'KeyA', key: 'a', target: $('talk') };
  document.fire('keydown', other);
  assert.equal(other.prevented, undefined, 'not Space');
  assert.equal(media.asks, asks);
  assert.equal(state(), 'idle');
});

await t('F6 window blur while Space is held sends; the late keyup does nothing', async () => {
  const n = xhrs.length;
  document.fire('keydown', space());
  await flush();
  advance(1000);
  fireWindow('blur');
  await flush();
  assert.equal(xhrs.length, n + 1);
  document.fire('keyup', space());
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
});

await t('F6 a tap on the button does not end a Space press, and Space does not end a mouse press', async () => {
  const n = xhrs.length;
  document.fire('keydown', space());
  await flush();
  $('talk').fire('pointerup');
  $('talk').fire('lostpointercapture');
  await flush();
  assert.equal(state(), 'recording');
  advance(1000);
  document.fire('keyup', space());
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
  $('talk').fire('pointerdown');
  await flush();
  document.fire('keydown', space());
  document.fire('keyup', space());
  await flush();
  assert.equal(state(), 'recording');
  advance(1000);
  $('talk').fire('pointerup');
  await flush();
  assert.equal(xhrs.length, n + 2);
  await sendDone();
});

await t('F6 a mic that fails with Space still down: no retry on each repeat, and its keyup leaves a mouse press alone', async () => {
  const n = xhrs.length;
  const asks = media.asks;
  media.fail = Object.assign(new Error('Permission denied'), { name: 'NotAllowedError' });
  try {
    document.fire('keydown', space());
    await flush();
  } finally {
    media.fail = null;
  }
  assert.equal(state(), 'error');
  assert.equal($('status').textContent, 'Microphone: Permission denied');
  document.fire('keydown', space({ repeat: true }));
  document.fire('keydown', space());
  await flush();
  assert.equal(media.asks, asks + 1, 'no new mic request while Space is still down');
  $('talk').fire('pointerdown');
  await flush();
  assert.equal(state(), 'recording');
  document.fire('keyup', space());
  await flush();
  assert.equal(state(), 'recording', 'the Space keyup did not end the mouse press');
  advance(1000);
  $('talk').fire('pointerup');
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
  assert.equal(state(), 'idle');
});

await t('A1 a Space keyup with Option held, or on a field, still ends a Space press', async () => {
  for (const extra of [{ altKey: true }, { target: { tagName: 'SELECT' } }]) {
    const n = xhrs.length;
    document.fire('keydown', space());
    await flush();
    assert.equal(state(), 'recording');
    advance(1000);
    const up = space(extra);
    document.fire('keyup', up);
    await flush();
    assert.equal(up.prevented, true, JSON.stringify(extra));
    assert.equal(xhrs.length, n + 1, JSON.stringify(extra));
    await sendDone();
  }
  const stray = space({ target: { tagName: 'INPUT' } }); // Space typed in a field, no press held
  document.fire('keyup', stray);
  assert.equal(stray.prevented, undefined);
});

await t('A3 "no speech" with more notes joined after it still names the mic', async () => {
  await record();
  await sendDone({ ...SILENT, note: 'no speech; no audio: kokoro down', maxVolumeDb: -91 });
  assert.match($('note').textContent, /^Your mic "Fake Mic" sent only silence\./);
  await record();
  await sendDone({ ...SILENT, note: 'no speechless', maxVolumeDb: -91 });
  assert.equal($('note').hidden, true);
});

await t('A4/B1 a mouse pick of a repo gives up focus, so hold-Space works next; a keyboard pick keeps it', async () => {
  const before = $('repo').blurred || 0;
  $('repo').value = 'r1';
  $('repo').fire('pointerdown');
  $('repo').fire('change');
  await flush();
  assert.equal($('repo').blurred, before + 1);
  $('repo').fire('keydown');
  $('repo').fire('change');
  await flush();
  assert.equal($('repo').blurred, before + 1, 'arrow keys keep working');
});

await t('A5 a mic prompt that takes the touch (pointercancel) does not blame the user', async () => {
  const n = xhrs.length;
  media.hold = true;
  try {
    $('talk').fire('pointerdown');
    await flush();
    $('talk').fire('pointercancel');
    await flush();
  } finally {
    media.hold = false;
    media.open();
    await flush();
  }
  assert.equal(xhrs.length, n);
  assert.equal(state(), 'idle');
  assert.equal($('status').textContent, 'Hold to talk');
  assert.ok(media.allStopped(), 'the late mic is closed');
});

await t('T7 Space up before the mic opens gets the hint; a blur before it opens does not', async () => {
  for (const [end, want] of [['keyup', 'Released before the mic opened. Hold until "Recording" shows.'], ['blur', 'Hold to talk']]) {
    const n = xhrs.length;
    media.hold = true;
    let early;
    try {
      document.fire('keydown', space());
      await flush();
      if (end === 'keyup') document.fire('keyup', space());
      else fireWindow('blur');
      await flush();
      early = $('status').textContent;
    } finally {
      media.hold = false;
      media.open();
      await flush();
    }
    assert.equal(early, 'Hold to talk', end);
    assert.equal(xhrs.length, n, end);
    assert.equal(state(), 'idle', end);
    assert.equal($('status').textContent, want, end);
    assert.ok(media.allStopped(), end);
    document.fire('keyup', space()); // the real key comes up later: nothing happens
  }
});

await t('T7 hiding the page with Space held, then coming back: the next Space records', async () => {
  const n = xhrs.length;
  document.fire('keydown', space());
  await flush();
  document.visibilityState = 'hidden';
  for (const f of document.handlers.visibilitychange) f();
  await flush();
  assert.equal(xhrs.length, n, 'a recording cut by hiding is dropped');
  document.visibilityState = 'visible';
  for (const f of document.handlers.visibilitychange) f();
  await flush();
  document.fire('keydown', space()); // no keyup came for the first press
  await flush();
  assert.equal(state(), 'recording');
  advance(1000);
  document.fire('keyup', space());
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
});

await t('U1/U2 an early release while the last turn still uploads keeps "Sending…", also after the mic arrives', async () => {
  await record();
  const x = xhrs.at(-1); // upload not done yet
  assert.equal(state(), 'sending');
  media.hold = true;
  let early;
  try {
    $('talk').fire('pointerdown');
    await flush();
    $('talk').fire('pointerup');
    await flush();
    early = [state(), $('status').textContent];
  } finally {
    media.hold = false;
    media.open();
    await flush();
  }
  assert.deepEqual(early, ['sending', 'Sending…']);
  assert.deepEqual([state(), $('status').textContent], ['sending', 'Sending…']);
  x.upload.onload();
  assert.equal(state(), 'thinking');
  await reply(x);
  endClip();
  assert.equal(state(), 'idle');
});

await t('X1 Space let go while Cmd is down (no Space keyup): the Cmd keyup ends the press', async () => {
  const n = xhrs.length;
  document.fire('keydown', space());
  await flush();
  assert.equal(state(), 'recording');
  advance(1000);
  document.fire('keyup', { key: 'Meta', code: 'MetaLeft', target: $('talk') });
  await flush();
  assert.equal(xhrs.length, n + 1);
  await sendDone();
  document.fire('keyup', { key: 'Meta', code: 'MetaLeft', target: $('talk') }); // no Space press: nothing
  await flush();
  assert.equal(xhrs.length, n + 1);
  assert.equal(state(), 'idle');
});

await t('T1 an early release in the error state goes back to idle at once', async () => {
  media.fail = Object.assign(new Error('Busy'), { name: 'NotReadableError' });
  try {
    await record();
  } finally {
    media.fail = null;
  }
  assert.equal(state(), 'error');
  media.hold = true;
  let early;
  try {
    $('talk').fire('pointerdown');
    await flush();
    $('talk').fire('pointerup');
    await flush();
    early = [state(), $('status').textContent];
  } finally {
    media.hold = false;
    media.open();
    await flush();
  }
  assert.deepEqual(early, ['idle', 'Hold to talk']);
});

await t('A6 an early release during a turn reads as one sentence before "Thinking"', async () => {
  await record();
  const x = xhrs.at(-1);
  x.upload.onload();
  assert.equal(state(), 'thinking');
  media.hold = true;
  let waiting;
  try {
    $('talk').fire('pointerdown');
    await flush();
    $('talk').fire('pointerup');
    await flush();
    waiting = [state(), $('status').textContent];
  } finally {
    media.hold = false;
    media.open();
    await flush();
  }
  assert.deepEqual(waiting, ['thinking', 'Thinking in r1…'], 'T1: back to the turn at once, not "Opening microphone…"');
  assert.equal(state(), 'thinking');
  assert.equal($('status').textContent, 'Released before the mic opened. Hold until "Recording" shows. Thinking in r1…');
  await reply(x);
  endClip();
  assert.equal(state(), 'idle');
});

await t('A7 a too-short Space press says to hold Space', async () => {
  const n = xhrs.length;
  document.fire('keydown', space());
  await flush();
  advance(100);
  document.fire('keyup', space());
  await flush();
  assert.equal(xhrs.length, n);
  assert.equal($('status').textContent, 'Hold Space while you speak');
  await record(100);
  assert.equal($('status').textContent, 'Hold to talk (hold the button while you speak)');
});

await t('F6 a desktop (fine pointer) shows the Space hint when idle', async () => {
  globalThis.matchMedia = (q) => ({ matches: q === '(pointer: fine)' });
  try {
    await record();
    await sendDone();
    assert.equal($('status').textContent, 'Hold to talk, or hold Space');
  } finally {
    delete globalThis.matchMedia;
  }
  await record();
  await sendDone();
  assert.equal($('status').textContent, 'Hold to talk');
});

// ---------- Phase 3: stream turns ----------
let runN = 0;
// startStream records, gets 202 {runId} and returns the turn's EventSource
// with a push helper that numbers the events.
async function startStream() {
  await record();
  const x = xhrs.at(-1);
  assert.equal(x.url, '/api/turn?stream=1');
  x.upload.onload();
  const runId = `t_20261212T120000_${String(++runN).padStart(4, '0')}`;
  const n = sources.length;
  x.respond(202, { runId });
  await flush();
  assert.equal(sources.length, n + 1);
  const es = sources.at(-1);
  assert.equal(es.url, `/api/turns/${runId}/events`);
  const s = { x, es, runId, id: -1 };
  s.push = async (ev) => { s.es.push(ev, ++s.id); await flush(); };
  s.audio = (seq, text = 'x') => s.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq, url: `/audio/${runId}_${seq}.wav`, text } });
  s.text = (id, delta) => s.push({ type: 'TEXT_MESSAGE_CONTENT', messageId: id, delta });
  s.finish = (extra = {}) => s.push({ type: 'RUN_FINISHED', threadId: 'r1', runId, timestamp: Date.now(),
    result: { transcript: 'hello there', reply: 'Final answer.', audio: `${runId}.wav`, clientId: x.form.get('clientId'), ...extra } });
  return s;
}
const played = () => plays.map((p) => p.replace(/^blob:/, ''));

await t('F4 stream turn: an all-zero memo from a mic with no name still warns', async () => {
  media.label = '';
  try {
    const s = await startStream();
    await s.finish({ ...SILENT, maxVolumeDb: -91 });
    assert.equal($('note').textContent, "Your mic sent only silence. Choose another mic in the browser's site settings.");
  } finally {
    media.label = 'Fake Mic';
    if (state() === 'speaking') endClip();
    await flush();
  }
  assert.equal(state(), 'idle');
});

await t('stream turn: transcript, text, clips in seq order, speaking -> thinking -> speaking -> idle', async () => {
  plays.length = 0;
  const s = await startStream();
  assert.equal(state(), 'thinking');
  await s.push({ type: 'RUN_STARTED', threadId: 'r1', runId: s.runId });
  await s.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'hello there' } });
  assert.equal($('transcript').textContent, 'You: hello there');
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0', role: 'assistant' });
  await s.text('m0', 'Part one, ');
  await s.text('m0', 'part two.');
  assert.equal($('reply').children[0].textContent, 'Part one, part two.');
  assert.equal($('reply').hidden, false);
  await s.audio(1);
  assert.equal(plays.length, 0); // seq 1 waits for seq 0
  await s.audio(0);
  assert.deepEqual(played(), [`/audio/${s.runId}_0.wav`]);
  assert.equal(state(), 'speaking');
  endClip(); await flush();
  assert.deepEqual(played().slice(1), [`/audio/${s.runId}_1.wav`]);
  assert.equal(state(), 'speaking');
  endClip(); await flush();
  assert.equal(state(), 'thinking');
  assert.equal($('status').textContent, 'Still working in r1…');
  await s.audio(2);
  assert.equal(state(), 'speaking');
  const rows = $('history').children.length;
  await s.finish();
  assert.equal(s.es.readyState, 2);
  assert.equal($('history').children.length, rows + 1);
  assert.equal(state(), 'speaking');
  endClip(); await flush();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 3);
  assert.ok(revoked.includes(`blob:/audio/${s.runId}_0.wav`) && revoked.includes(`blob:/audio/${s.runId}_2.wav`));
});

await t('stream turn: tool status, a new TEXT_MESSAGE_START replaces the text', async () => {
  const s = await startStream();
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.text('m0', 'Let me look.');
  await s.push({ type: 'TOOL_CALL_START', toolCallId: 'tc1', toolCallName: 'Read', parentMessageId: 'm0' });
  assert.equal($('status').textContent, 'Using Read…');
  await s.push({ type: 'TOOL_CALL_ARGS', toolCallId: 'tc1', delta: '{"file_path":"/repo/' });
  await s.push({ type: 'TOOL_CALL_ARGS', toolCallId: 'tc1', delta: 'cmd/main.go"}' });
  await s.push({ type: 'TOOL_CALL_END', toolCallId: 'tc1' });
  assert.equal($('status').textContent, 'Reading main.go…');
  await s.push({ type: 'TOOL_CALL_START', toolCallId: 'tc2', toolCallName: 'Grep' });
  await s.push({ type: 'TOOL_CALL_ARGS', toolCallId: 'tc2', delta: '{"pattern":"listen"}' });
  await s.push({ type: 'TOOL_CALL_END', toolCallId: 'tc2' });
  assert.equal($('status').textContent, 'Searching for listen…');
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm1' });
  await s.text('m1', 'It listens on 8080.');
  assert.equal($('reply').children.length, 1);
  assert.equal($('reply').children[0].textContent, 'It listens on 8080.');
  await s.push({ type: 'SOMETHING_NEW', x: 1 }); // ignored
  await s.finish({ audio: '' });
  assert.equal(state(), 'idle');
  assert.equal($('reply').children[0].textContent, 'Final answer.');
  assert.match($('note').textContent, /no audio/);
});

await t('stream turn: Stop mutes the rest, the text keeps updating', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.audio(0);
  assert.equal(state(), 'speaking');
  $('stop').fire('click');
  await flush();
  assert.equal(state(), 'thinking');
  await s.audio(1);
  await s.text('m0', 'still here');
  assert.equal(plays.length, 1);
  assert.equal($('reply').children[0].textContent, 'still here');
  await s.finish();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 1);
});

await t('stream turn: RUN_ERROR shows the stage text', async () => {
  const s = await startStream();
  await s.push({ type: 'RUN_ERROR', message: 'Not logged in', code: 'claude', metadata: { runId: s.runId, transcript: 'hello there' } });
  assert.equal(state(), 'error');
  assert.equal($('status').textContent, 'Claude failed: Not logged in');
  assert.equal(s.es.readyState, 2);
  assert.equal($('history').children.at(-1).className, 'row error');
});

await t('stream turn: CONNECTING waits, CLOSED before the end starts the clientId catch-up', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  const hist = () => net.calls.filter((c) => c.startsWith('/api/history')).length;
  const before = hist();
  s.es.fail('CONNECTING');
  await flush();
  assert.equal(hist(), before);
  assert.equal(state(), 'thinking');
  const id = s.x.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 'mine', reply: 'caught up', audio: `${s.runId}.wav`, clientId: id } }];
  s.es.fail('CLOSED');
  await flush(); await flush();
  assert.ok(hist() > before);
  assert.equal($('reply').children[0].textContent, 'caught up');
  assert.deepEqual(played(), [`/audio/${s.runId}.wav`]); // nothing of it played yet, so the joined file
  endClip(); await flush();
  assert.equal(state(), 'idle');
  net.history = () => [];
});

const hide = async () => { document.visibilityState = 'hidden'; document.handlers.visibilitychange.forEach((f) => f()); await flush(); };
const show = async () => { document.visibilityState = 'visible'; document.handlers.visibilitychange.forEach((f) => f()); await flush(); };
const quiet = () => new Promise((r) => setTimeout(r, 300));

await t('P16 back in front mid-turn: reopens after the last id, plays only the missed clips', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.audio(0);
  endClip(); await flush();
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await hide();
  s.es.readyState = 2; // iOS dropped it while the app was suspended
  await show();
  const es2 = sources.at(-1);
  assert.notEqual(es2, s.es);
  assert.equal(es2.url, `/api/turns/${s.runId}/events?after=${s.id}`);
  s.es = es2;
  await s.audio(1);
  await s.audio(2);
  assert.equal(plays.length, 1); // held until the burst is over
  await quiet(); await flush();
  assert.equal(plays.length, 1); // no timer ends it: the server says when (C2)
  s.es.caughtUp(s.id); await flush(); // the browser hands it the last id; not taken as a repeat
  assert.deepEqual(played(), [0, 1].map((n) => `/audio/${s.runId}_${n}.wav`));
  endClip(); await flush();
  assert.equal(played().at(-1), `/audio/${s.runId}_2.wav`);
  endClip(); await flush();
  await s.audio(3); // live again
  assert.equal(played().at(-1), `/audio/${s.runId}_3.wav`);
  await s.finish();
  endClip(); await flush();
  assert.equal(state(), 'idle');
});

await t('P16 back in front after the turn finished: shows the reply, plays nothing', async () => {
  plays.length = 0;
  const s = await startStream();
  await hide();
  s.es.readyState = 2;
  await show();
  s.es = sources.at(-1);
  assert.equal(s.es.url, `/api/turns/${s.runId}/events`); // no event seen yet, so from the start
  await s.audio(0);
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.finish();
  await quiet(); await flush();
  assert.equal(plays.length, 0);
  assert.equal(state(), 'idle');
  assert.equal($('reply').children[0].textContent, 'Final answer.');
});

await t('P16 reopened stream that closes at once (204) uses the catch-up and plays nothing', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  await hide();
  s.es.readyState = 2;
  await show();
  const es2 = sources.at(-1);
  assert.equal(es2.url, `/api/turns/${s.runId}/events?after=0`);
  const id = s.x.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 't', reply: 'done while away', audio: `${s.runId}.wav`, clientId: id } }];
  es2.fail('CLOSED');
  await flush(); await flush();
  assert.equal($('reply').children[0].textContent, 'done while away');
  assert.equal(plays.length, 0);
  assert.equal(state(), 'idle');
  net.history = () => [];
});

await t('P16 back in front while the browser reconnects by itself: a turn that finished meanwhile plays nothing', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.audio(0);
  endClip(); await flush();
  await hide();
  const old = s.es;
  old.readyState = 0; // the browser is already retrying with Last-Event-ID
  await show();
  s.es = sources.at(-1);
  assert.notEqual(s.es, old); // reopened anyway (C1)
  assert.equal(old.readyState, 2);
  assert.equal(s.es.url, `/api/turns/${s.runId}/events?after=0`);
  await s.audio(1); // the missed events arrive
  await s.finish(); // in the backlog, so no caughtUp follows
  await quiet(); await flush();
  assert.equal(plays.length, 1);
  assert.equal(state(), 'idle');
});

await t('C1 back in front with a stream that still reads as OPEN: closes it and reopens after the last id', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  await s.audio(0);
  endClip(); await flush();
  assert.equal(s.es.readyState, 1); // OPEN, though iOS may have dropped the socket
  await hide();
  const old = s.es;
  await show();
  s.es = sources.at(-1);
  assert.notEqual(s.es, old);
  assert.equal(old.readyState, 2);
  assert.equal(s.es.url, `/api/turns/${s.runId}/events?after=${s.id}`);
  await s.audio(1);
  assert.equal(plays.length, 1); // held until caughtUp
  s.es.caughtUp(s.id); await flush();
  assert.equal(played().at(-1), `/audio/${s.runId}_1.wav`);
  endClip(); await flush();
  await s.audio(2); // live
  assert.equal(played().at(-1), `/audio/${s.runId}_2.wav`);
  await s.finish();
  endClip(); await flush();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 3);
});

await t('C1 a reopened stream that closes before any event still uses the catch-up', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  await hide();
  await show(); // the old stream still read as OPEN
  const es2 = sources.at(-1);
  assert.equal(es2.url, `/api/turns/${s.runId}/events?after=0`);
  const id = s.x.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 't', reply: 'found by clientId', audio: `${s.runId}.wav`, clientId: id } }];
  es2.fail('CLOSED');
  await flush(); await flush();
  assert.equal($('reply').children[0].textContent, 'found by clientId');
  assert.equal(plays.length, 0);
  assert.equal(state(), 'idle');
  net.history = () => [];
});

await t('P16 a slow reconnect still holds the missed clips', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  await hide();
  s.es.readyState = 2;
  await show();
  s.es = sources.at(-1);
  await quiet(); // the reconnect takes longer than the quiet time
  await s.audio(0);
  await s.finish();
  await quiet(); await flush();
  assert.equal(plays.length, 0);
  assert.equal(state(), 'idle');
});

await t('C2 live text after coming back does not keep the clips held past caughtUp', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await hide();
  await show();
  s.es = sources.at(-1);
  await s.audio(0);
  await s.text('m0', 'missed ');
  assert.equal(plays.length, 0);
  s.es.caughtUp(s.id); await flush();
  assert.equal(plays.length, 1); // played while the text still streams
  await s.text('m0', 'live');
  assert.equal($('reply').children[0].textContent, 'missed live');
  await s.finish({ audio: '' });
  endClip(); await flush();
  assert.equal(state(), 'idle');
});

await t('C2 caughtUp never comes (older server): the hold ends 5 s after the stream opens', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.push({ type: 'RUN_STARTED' });
  await hide();
  await show();
  s.es = sources.at(-1);
  await s.audio(0);
  await new Promise((r) => setTimeout(r, 2000)); await flush();
  assert.equal(plays.length, 0); // past the old 1.5 s cap, still held
  await new Promise((r) => setTimeout(r, 3200)); await flush();
  assert.deepEqual(played(), [`/audio/${s.runId}_0.wav`]);
  await s.finish();
  endClip(); await flush();
  assert.equal(state(), 'idle');
});

await t('C2 a fresh turn: the first clip plays at once, caughtUp changes nothing', async () => {
  plays.length = 0;
  const s = await startStream();
  s.es.caughtUp(-1); await flush(); // nothing buffered yet
  await s.audio(0);
  assert.deepEqual(played(), [`/audio/${s.runId}_0.wav`]);
  await s.audio(1);
  s.es.caughtUp(s.id); await flush(); // the browser reconnected by itself while in front
  endClip(); await flush();
  assert.equal(played().at(-1), `/audio/${s.runId}_1.wav`);
  await s.finish();
  endClip(); await flush();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 2);
});

await t('stream turn: a short tap brings back the text so far', async () => {
  const s = await startStream();
  await s.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'first one' } });
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.text('m0', 'so far');
  await record(100);
  await flush();
  assert.equal(state(), 'thinking');
  assert.equal($('transcript').textContent, 'You: first one');
  assert.equal($('reply').hidden, false);
  assert.equal($('reply').children[0].textContent, 'so far');
  await s.finish({ audio: '' });
  assert.equal(state(), 'idle');
});

await t('stream turn: a catch-up answer while a clip plays keeps speaking, then plays the rest', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.audio(0);
  await s.audio(1);
  assert.equal(state(), 'speaking');
  const id = s.x.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 't', reply: 'from history', audio: `${s.runId}.wav`, clientId: id } }];
  s.es.fail('CLOSED');
  await flush(); await flush();
  assert.equal($('reply').children[0].textContent, 'from history');
  assert.equal(state(), 'speaking'); // the clip goes on
  endClip(); await flush();
  assert.equal(played().at(-1), `/audio/${s.runId}_1.wav`);
  endClip(); await flush();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 2);
  net.history = () => [];
});

await t('stream turn: a 409 on a second send keeps the first turn\'s stream', async () => {
  const s = await startStream();
  await s.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'first one' } });
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.text('m0', 'working on it');
  const n = sources.length;
  await record();
  const b = xhrs.at(-1);
  assert.equal($('reply').hidden, true); // the recording cleared the view
  b.upload.onload();
  b.respond(409, { error: 'still working on the last message for this repo', stage: '' });
  await flush();
  assert.equal(state(), 'thinking');
  assert.equal(sources.length, n);
  assert.notEqual(s.es.readyState, 2);
  assert.equal($('transcript').textContent, 'You: first one');
  assert.equal($('reply').children[0].textContent, 'working on it');
  await s.text('m0', ', almost done');
  assert.equal($('reply').children[0].textContent, 'working on it, almost done');
  await s.finish({ audio: '' });
  assert.equal(state(), 'idle');
});

await t('stream turn: clips of a turn answered while recording are not played', async () => {
  plays.length = 0;
  const s = await startStream();
  const rows = $('history').children.length;
  $('talk').fire('pointerdown');
  await flush();
  assert.equal(state(), 'recording');
  await s.audio(0);
  await s.finish();
  assert.equal(state(), 'recording');
  assert.equal(plays.length, 0);
  assert.equal($('history').children.length, rows + 1);
  advance(1000);
  $('talk').fire('pointerup');
  await flush();
  const b = xhrs.at(-1); b.upload.onload(); await reply(b);
  assert.deepEqual(plays, ['/audio/a.mp3']);
  endClip();
  assert.equal(state(), 'idle');
});

await t('stream turn: history Play mutes the reply clips, the turn keeps thinking', async () => {
  plays.length = 0;
  const s = await startStream();
  await s.audio(0);
  const row = $('history').children.find((li) => li.children[0]?.children?.[1]);
  row.children[0].children[1].fire('click');
  await flush();
  await s.audio(1);
  assert.equal(plays.length, 2); // the clip, then the history file
  assert.ok(!plays[1].startsWith('blob:'));
  endClip(); await flush();
  assert.equal(state(), 'thinking');
  await s.finish();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 2);
});

await t('C3 a history clip playing when the 202 arrives is stopped by the reply, newest wins', async () => {
  plays.length = 0;
  await record();
  const x = xhrs.at(-1);
  x.upload.onload();
  const row = $('history').children.find((li) => li.children[0]?.children?.[1]);
  row.children[0].children[1].fire('click');
  await flush();
  assert.equal(plays.length, 1);
  const runId = 't_20261212T120000_0900';
  x.respond(202, { runId });
  await flush();
  const es = sources.at(-1);
  es.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' }, 0);
  es.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 0, url: `/audio/${runId}_0.wav`, text: 'x' } }, 1);
  await flush();
  assert.equal(plays.length, 2); // the reply's first clip replaced the history clip
  assert.equal(played().at(-1), `/audio/${runId}_0.wav`);
  assert.equal(state(), 'speaking');
  endClip(); await flush();
  es.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 1, url: `/audio/${runId}_1.wav`, text: 'y' } }, 2);
  await flush();
  assert.equal(played().at(-1), `/audio/${runId}_1.wav`);
  endClip(); await flush();
  es.push({ type: 'RUN_FINISHED', threadId: 'r1', runId, timestamp: Date.now(), result: { reply: 'ok', audio: `${runId}.wav`, clientId: x.form.get('clientId') } }, 3);
  await flush();
  assert.equal(state(), 'idle');
  assert.equal(plays.length, 3);
});

await t('C3 a history Play after the reply started mutes the rest of the reply', async () => {
  plays.length = 0;
  await record();
  const x = xhrs.at(-1);
  x.upload.onload();
  const runId = 't_20261212T120000_0902';
  x.respond(202, { runId });
  await flush();
  const es = sources.at(-1);
  es.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 0, url: `/audio/${runId}_0.wav`, text: 'x' } }, 0);
  await flush();
  assert.equal(played().at(-1), `/audio/${runId}_0.wav`);
  const row = $('history').children.find((li) => li.children[0]?.children?.[1]);
  row.children[0].children[1].fire('click');
  await flush();
  const n = plays.length;
  es.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 1, url: `/audio/${runId}_1.wav`, text: 'y' } }, 1);
  await flush();
  assert.equal(plays.length, n); // the history clip goes on
  endClip(); await flush();
  assert.equal(plays.length, n);
  es.push({ type: 'RUN_FINISHED', threadId: 'r1', runId, timestamp: Date.now(), result: { reply: 'ok', audio: `${runId}.wav`, clientId: x.form.get('clientId') } }, 2);
  await flush();
  assert.equal(state(), 'idle');
});

await t('C3 a history clip that ended before the 202 leaves the reply to play', async () => {
  plays.length = 0;
  await record();
  const x = xhrs.at(-1);
  x.upload.onload();
  const row = $('history').children.find((li) => li.children[0]?.children?.[1]);
  row.children[0].children[1].fire('click');
  await flush();
  endClip(); await flush();
  const runId = 't_20261212T120000_0901';
  x.respond(202, { runId });
  await flush();
  const es = sources.at(-1);
  es.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 0, url: `/audio/${runId}_0.wav`, text: 'x' } }, 0);
  await flush();
  assert.deepEqual(played().slice(1), [`/audio/${runId}_0.wav`]);
  endClip(); await flush();
  es.push({ type: 'RUN_FINISHED', threadId: 'r1', runId, timestamp: Date.now(), result: { reply: 'ok', audio: `${runId}.wav`, clientId: x.form.get('clientId') } }, 1);
  await flush();
  assert.equal(state(), 'idle');
});

await t('P16 a catch-up after a normal return plays the rest as usual', async () => {
  plays.length = 0;
  const s = await startStream();
  await hide();
  s.es.readyState = 2;
  await show();
  s.es = sources.at(-1);
  await s.push({ type: 'RUN_STARTED' });
  s.es.caughtUp(s.id); await flush(); // live again
  await s.audio(0);
  await s.audio(1);
  assert.equal(plays.length, 1);
  const id = s.x.form.get('clientId');
  net.history = () => [{ type: 'RUN_FINISHED', timestamp: 1, result: { transcript: 't', reply: 'r', audio: `${s.runId}.wav`, clientId: id } }];
  s.es.fail('CLOSED');
  await flush(); await flush();
  endClip(); await flush();
  assert.equal(played().at(-1), `/audio/${s.runId}_1.wav`); // not dropped as "away"
  endClip(); await flush();
  assert.equal(state(), 'idle');
  net.history = () => [];
});

await t('stream turn: switching repo keeps the streaming text labelled with its repo', async () => {
  const s = await startStream();
  await s.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'first one' } });
  await s.push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await s.text('m0', 'so far');
  $('repo').value = 'r2';
  $('repo').fire('change');
  await flush();
  assert.equal($('transcript').textContent, 'In r1. You: first one');
  await s.text('m0', ' and more');
  assert.equal($('transcript').hidden, false);
  assert.equal($('reply').children[0].textContent, 'so far and more');
  await s.finish({ audio: '' });
  $('repo').value = 'r1'; $('repo').fire('change'); await flush();
});

await t('stream turn: a clip that fails to fetch plays from the server', async () => {
  plays.length = 0;
  const s = await startStream();
  net.audioFail = true;
  await s.audio(0);
  net.audioFail = false;
  assert.deepEqual(plays, [`/audio/${s.runId}_0.wav`]);
  await s.push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 1, url: 'https://evil.example/x.wav' } });
  endClip(); await flush();
  assert.equal(plays.length, 1); // not an /audio/ name: ignored
  await s.finish();
  assert.equal(state(), 'idle');
});

await t('P17 ?stream=0 stores off and uses the plain POST, ?stream=1 turns it back on', async () => {
  location.search = '?stream=0';
  $('retry').fire('click');
  await flush();
  assert.equal(store.stream, 'off');
  location.search = '';
  $('retry').fire('click');
  await flush();
  await record();
  let x = xhrs.at(-1);
  assert.equal(x.url, '/api/turn');
  x.upload.onload(); await reply(x); endClip();
  location.search = '?stream=1';
  $('retry').fire('click');
  await flush();
  assert.equal(store.stream, undefined);
  location.search = '';
  await record();
  x = xhrs.at(-1);
  assert.equal(x.url, '/api/turn?stream=1');
  x.upload.onload(); await reply(x); endClip();
  assert.equal(state(), 'idle');
});

// ---------- golden: the real server's recorded responses ----------
// tools/webtest/golden/ holds what the real binary sent for one plain and two
// stream turns (internal/integration TestGolden, which also fails when the
// server's format drifts from these files). Here they go into the app as
// recorded, byte for byte: XHR bodies, fetch bodies, SSE data lines and ids.
const G = {
  info: recorded('info.json'), repos: recorded('repos.json'), empty: recorded('history-empty.json'),
  plain: recorded('plain-turn.json'), accepted: recorded('stream-accepted.json'), sse: recorded('stream.sse'),
  history: recorded('history.json'),
};
const frames = parseSSE(G.sse.text);
const PLAIN_RUN = 't_20260101T000000_0001';
const STREAM_RUN = 't_20260101T000000_0002';
const SAID = 'What changed in the last commit?'; // the fake whisper's transcript
const PLAIN_REPLY = 'Fake reply about **the repo**.';
const STREAM_REPLY = 'The config sets `listen` to `127.0.0.1:8080`. Tailscale Serve forwards HTTPS to it.';
let goldenHistory = G.empty;

// ---------- perf Task 1: timing marks ----------
const ORDER = ['press', 'micLive', 'release', 'recStop', 'uploaded', 'accepted', 'firstEvent', 'transcript',
  'firstText', 'firstAudioEvent', 'clipReady', 'firstPlay', 'done'];
const SAME_MOMENT = new Set(['recStop']); // the recorder stops in the release itself
const timings = () => JSON.parse(store.timings || '[]');
const withDelays = async (fn) => {
  Object.assign(timing, { startDelay: 5, playingDelay: 5, fetchDelay: 5 });
  try { return await fn(); } finally { Object.assign(timing, { startDelay: 0, playingDelay: 0, fetchDelay: 0 }); }
};

// timedStream runs a stream turn with two clips and time moving between
// every step, so each mark gets its own time. It returns the states seen.
async function timedStream() {
  plays.length = 0;
  const t0 = performance.now();
  const seen = [];
  const see = () => { if (seen.at(-1) !== state()) seen.push(state()); };
  $('talk').fire('pointerdown');
  await flush(); see();
  advance(1000);
  $('talk').fire('pointerup');
  await flush(); see();
  const x = xhrs.at(-1);
  advance(10); x.upload.onload(); see();
  const runId = `t_20261212T120000_${String(++runN).padStart(4, '0')}`;
  advance(10); x.respond(202, { runId }); await flush(); see();
  const es = sources.at(-1);
  let id = -1;
  const push = async (ev) => { advance(10); es.push(ev, ++id); await flush(); see(); };
  await push({ type: 'RUN_STARTED', threadId: 'r1', runId });
  await push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'hi' } });
  await push({ type: 'TEXT_MESSAGE_START', messageId: 'm0' });
  await push({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm0', delta: 'Hello.' });
  await push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 0, url: `/audio/${runId}_0.wav`, text: 'Hello.' } });
  const afterFirstClip = performance.now() - t0; // ms after the press
  const lineWhileRunning = $('timing').hidden ? '' : $('timing').textContent;
  await push({ type: 'CUSTOM', name: 'voice.audio', value: { seq: 1, url: `/audio/${runId}_1.wav`, text: 'More.' } });
  await push({ type: 'RUN_FINISHED', threadId: 'r1', runId, timestamp: Date.now(),
    result: { transcript: 'hi', reply: 'Hello. More.', audio: `${runId}.wav`, clientId: x.form.get('clientId') } });
  advance(10); endClip(); await flush(); see(); // seq 1 plays now
  advance(10); endClip(); await flush(); see();
  return { x, runId, seen, afterFirstClip, lineWhileRunning };
}

await t('timing off: marks are kept nowhere, nothing is shown or logged', async () => {
  delete store.timing; delete store.timings; infos.length = 0;
  await withDelays(timedStream);
  assert.equal(state(), 'idle');
  assert.equal(store.timings, undefined);
  assert.equal($('timing').hidden, true);
  assert.equal(infos.filter((a) => a[0] === 'timing').length, 0);
});

await t('timing on: a stream turn records every mark in order, from its own event, and shows one line', async () => {
  delete store.timing;
  const off = (await withDelays(timedStream)).seen;
  store.timing = 'on'; delete store.timings; infos.length = 0;
  const { x, seen, afterFirstClip, lineWhileRunning } = await withDelays(timedStream);
  // No line while the turn still runs, even once its first clip plays.
  assert.equal(lineWhileRunning, '');
  // The marks only record: the same turn goes through the same states.
  assert.deepEqual(seen, off);
  const list = timings();
  assert.equal(list.length, 1);
  const e = list[0];
  assert.equal(e.clientId, x.form.get('clientId'));
  assert.equal(e.repo, 'r1');
  assert.equal(e.outcome, 'finished');
  assert.equal(e.press, 0);
  for (let i = 1; i < ORDER.length; i++) {
    const k = ORDER[i], prev = ORDER[i - 1];
    assert.ok(typeof e[k] === 'number', `mark ${k} missing in ${JSON.stringify(e)}`);
    if (SAME_MOMENT.has(k)) assert.ok(e[k] >= e[prev], `${k} before ${prev}: ${JSON.stringify(e)}`);
    else assert.ok(e[k] > e[prev], `${k} (${e[k]}) not after ${prev} (${e[prev]}): ${JSON.stringify(e)}`);
  }
  // seq 1 playing later does not move the first sound.
  assert.ok(e.firstPlay <= afterFirstClip, `firstPlay ${e.firstPlay} moved by seq 1 (seq 0 had played by ${afterFirstClip})`);
  assert.equal($('timing').hidden, false);
  assert.match($('timing').textContent, /^mic 5 · upload 10 · transcript \d+ · first text \d+ · first sound \d+ ms$/);
  assert.doesNotMatch($('note').textContent, /mic/);
  assert.ok(infos.some((a) => a[0] === 'timing' && a[1] === e.clientId), 'full list logged');
});

await t('timing on: a plain turn marks its first sound when the player starts, and no 202', async () => {
  store.timing = 'on'; delete store.timings;
  localStorage.setItem('stream', 'off');
  try {
    $('retry').fire('click'); await flush(); // start() reads the stream setting
    await withDelays(async () => {
      await record();
      const x = xhrs.at(-1);
      assert.equal(x.url, '/api/turn');
      advance(5); x.upload.onload();
      advance(5); await reply(x);
    });
    const e = timings().at(-1);
    assert.equal(e.accepted, undefined);
    assert.ok(e.firstPlay > e.done && e.done > e.uploaded, JSON.stringify(e));
    assert.equal($('timing').hidden, false);
    endClip();
  } finally {
    localStorage.removeItem('stream');
    $('retry').fire('click'); await flush();
  }
});

await t('timing on: an answer that lands during a new recording does not show its line over it', async () => {
  store.timing = 'on';
  await record();
  const a = xhrs.at(-1); a.upload.onload();
  $('talk').fire('pointerdown'); await flush();
  assert.equal(state(), 'recording');
  await reply(a);
  assert.equal($('timing').hidden, true);
  assert.ok(timings().some((e) => e.clientId === a.form.get('clientId')), 'still kept');
  advance(1000); $('talk').fire('pointerup'); await flush();
  const b = xhrs.at(-1); b.upload.onload(); await reply(b); endClip();
});

await t('timing on: an older turn that ends later does not draw its line under the newer answer', async () => {
  store.timing = 'on';
  const a = await startStream(); // in r1
  await a.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'first' } });
  $('repo').value = 'r2'; $('repo').fire('change'); await flush();
  advance(300);
  const b = await startStream(); // in r2, sent while a runs
  advance(50);
  await b.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'second' } });
  await b.finish();
  const shown = $('timing').textContent;
  assert.match(shown, /^mic /);
  advance(500);
  await a.finish();
  assert.equal($('timing').textContent, shown);
  assert.ok(timings().some((e) => e.clientId === a.x.form.get('clientId') && e.done !== undefined), 'a is kept');
  $('repo').value = 'r1'; $('repo').fire('change'); await flush();
});

await t('timing on: a repo change clears the line, and a later first sound does not draw it back', async () => {
  store.timing = 'on';
  localStorage.setItem('stream', 'off');
  try {
    $('retry').fire('click'); await flush();
    await record();
    const x = xhrs.at(-1); x.upload.onload();
    // The answer is shown, but its clip has not started yet.
    timing.playingDelay = 0;
    const realPlay = $('player').play;
    let startPlaying = null;
    $('player').play = function () { this.playing = true; startPlaying = () => this.fire('playing'); return Promise.resolve(); };
    await reply(x);
    assert.equal($('timing').hidden, false);
    $('repo').value = 'r2'; $('repo').fire('change'); await flush();
    assert.equal($('timing').hidden, true);
    startPlaying(); await flush();
    assert.equal($('timing').hidden, true);
    $('player').play = realPlay;
    endClip();
    $('repo').value = 'r1'; $('repo').fire('change'); await flush();
  } finally {
    localStorage.removeItem('stream');
    $('retry').fire('click'); await flush();
  }
});

await t('timing on: the 120 s limit marks the release, and the later lift does not move it', async () => {
  store.timing = 'on';
  $('talk').fire('pointerdown'); await flush();
  advance(120001);
  await new Promise((r) => setTimeout(r, 300)); // the app's 250 ms recording timer
  await flush();
  assert.equal(state(), 'sending');
  advance(5000);
  $('talk').fire('pointerup'); await flush();
  const x = xhrs.at(-1); x.upload.onload(); await reply(x); endClip();
  const e = timings().find((v) => v.clientId === x.form.get('clientId'));
  assert.ok(Math.abs(e.release - 120001) <= 1 && e.release <= e.recStop, JSON.stringify(e));
});

await t("timing on: a press refused while this phone's earlier turn runs is kept as refused", async () => {
  store.timing = 'on';
  const a = await startStream();
  await a.push({ type: 'CUSTOM', name: 'voice.transcript', value: { text: 'first' } });
  await record();
  const b = xhrs.at(-1); b.upload.onload();
  b.respond(409, { error: 'busy', stage: '' }); await flush();
  assert.equal(state(), 'thinking');
  const e = timings().find((v) => v.clientId === b.form.get('clientId'));
  assert.equal(e.outcome, 'refused');
  assert.equal(e.done, undefined);
  assert.equal($('timing').hidden, true);
  await a.finish();
});

await t('timing on: a refused turn is kept with its outcome, has no done mark and draws no line', async () => {
  store.timing = 'on';
  await record();
  const x = xhrs.at(-1); x.upload.onload();
  x.respond(409, { error: 'busy', stage: '' }); await flush();
  const e = timings().find((v) => v.clientId === x.form.get('clientId'));
  assert.equal(e.outcome, 'refused');
  assert.equal(e.done, undefined);
  assert.equal($('timing').hidden, true);
});

await t('timing on: the store keeps the last 20 turns, updated in place', async () => {
  store.timing = 'on';
  store.timings = JSON.stringify(Array.from({ length: 25 }, (_, i) => ({ clientId: `old${i}` })));
  const { x } = await timedStream();
  const list = timings();
  assert.equal(list.length, 20);
  assert.equal(list[0].clientId, 'old6');
  assert.equal(list.filter((e) => e.clientId === x.form.get('clientId')).length, 1);
});

await t('timing: storage that throws never stops a turn', async () => {
  store.timing = 'on';
  const real = localStorage.setItem, realGet = localStorage.getItem, warn = console.warn;
  localStorage.setItem = () => { throw new Error('QuotaExceededError'); };
  localStorage.getItem = (k) => { if (k === 'timing' || k === 'timings') throw new Error('SecurityError'); return realGet(k); };
  console.warn = () => {};
  try {
    const { seen } = await timedStream();
    assert.equal(state(), 'idle');
    assert.ok(seen.includes('speaking'), seen.join(' '));
  } finally {
    localStorage.setItem = real;
    localStorage.getItem = realGet;
    console.warn = warn;
  }
});

await t('timing: app ready is kept once per page load; ?timing=0 turns it off, ?timing=1 on', async () => {
  try {
    assert.match(store.timingAppReady, /^\d+$/); // taken at the first start()
    const first = store.timingAppReady;
    location.search = '?timing=0';
    $('retry').fire('click'); await flush();
    assert.equal(store.timing, undefined);
    location.search = '?timing=1';
    $('retry').fire('click'); await flush();
    assert.equal(store.timing, 'on');
    assert.equal(store.timingAppReady, first); // not taken again on Retry
  } finally {
    location.search = '';
  }
});

async function useGolden(search) {
  net.raw = (path) => {
    if (path === '/api/info') return G.info;
    if (path === '/api/repos') return G.repos;
    if (path.startsWith('/api/history?repo=ernie&')) return goldenHistory;
    return undefined;
  };
  location.search = search;
  $('retry').fire('click');
  await flush();
  location.search = '';
}

async function startGoldenStream() {
  await record();
  const x = xhrs.at(-1);
  assert.equal(x.url, G.accepted.path);
  x.upload.onload();
  const n = sources.length;
  x.respondRaw(G.accepted.status, G.accepted.text);
  await flush();
  assert.equal(sources.length, n + 1);
  const es = sources.at(-1);
  assert.equal(es.url, G.sse.path);
  return es;
}

await t('golden: the app loads the recorded info, repos and empty history', async () => {
  const before = net.calls.length;
  await useGolden('?stream=0');
  const calls = net.calls.slice(before);
  for (const g of [G.info, G.repos, G.empty]) assert.ok(calls.includes(g.path), `no request for ${g.path}: ${calls}`);
  assert.deepEqual($('repo').children.map((o) => o.value), ['ernie', 'second']);
  assert.equal($('repo').value, 'ernie');
  assert.equal($('history').children.length, 0);
  assert.equal(state(), 'idle');
  assert.equal(store.stream, 'off');
});

await t('golden: a plain turn shows the recorded answer and plays its audio', async () => {
  plays.length = 0;
  infos.length = 0;
  await record();
  const x = xhrs.at(-1);
  assert.equal(x.url, G.plain.path);
  assert.equal(x.timeout, JSON.parse(G.info.text).turnTimeoutMs + 30000);
  assert.equal(x.form.get('repo'), 'ernie');
  x.upload.onload();
  x.respondRaw(G.plain.status, G.plain.text);
  await flush();
  assert.equal(state(), 'speaking');
  assert.equal($('transcript').textContent, `You: ${SAID}`);
  assert.equal($('reply').children[0].textContent, PLAIN_REPLY);
  assert.equal($('note').hidden, true);
  assert.ok(infos.some((a) => a[0] === 'level' && a[1] === x.form.get('clientId') && a[2] === -12.3), 'the app reads maxVolumeDb');
  assert.deepEqual(plays, [`/audio/${PLAIN_RUN}.wav`]);
  endClip();
  assert.equal(state(), 'idle');
  const row = $('history').children.at(-1);
  assert.equal(row.className, 'row');
  assert.equal(row.children[1].textContent, `You: ${SAID}`);
});

await t('golden: the recorded stream turn shows its text and tool, plays every clip in order, ends idle', async () => {
  await useGolden('?stream=1');
  plays.length = 0;
  infos.length = 0;
  const es = await startGoldenStream();
  const statuses = new Set();
  const shown = [];
  for (const f of frames) {
    es.pushRaw(f.data, f.id);
    await flush();
    statuses.add($('status').textContent);
    const text = $('reply').hidden ? '' : $('reply').children.map((c) => c.textContent).join('\n');
    if (!f.data.includes('"RUN_FINISHED"') && text && text !== shown.at(-1)) shown.push(text);
    if (state() === 'speaking') endClip(); // each clip is over at once
    await flush();
  }
  assert.ok(infos.some((a) => a[0] === 'level' && a[2] === -12.3), 'the app reads maxVolumeDb');
  assert.equal(frames.filter((f) => f.id === null).length, 1); // the recorded voice.caughtUp
  assert.equal(es.readyState, 2);
  assert.ok(statuses.has('Using Read…') && statuses.has('Reading config.json…'), [...statuses].join(' | '));
  // The line before the tool call is only a voice block: it is spoken, not shown.
  // The text comes in pieces, all of it before RUN_FINISHED.
  assert.ok(shown.length > 1 && STREAM_REPLY.startsWith(shown[0].trim()), shown.join(' | '));
  assert.equal(shown.at(-1), STREAM_REPLY);
  assert.deepEqual(played(), [0, 1, 2].map((n) => `/audio/${STREAM_RUN}_${n}.wav`));
  assert.ok([0, 1, 2].every((n) => revoked.includes(`blob:/audio/${STREAM_RUN}_${n}.wav`)));
  assert.equal(state(), 'idle');
  assert.equal($('transcript').textContent, `You: ${SAID}`);
  assert.equal($('reply').children[0].textContent, STREAM_REPLY);
  const row = $('history').children.at(-1);
  assert.equal(row.className, 'row');
  assert.equal(row.children[2].children[0].textContent, STREAM_REPLY);
});

await t('golden: the recorded stream with the first clip still playing: the rest wait their turn', async () => {
  plays.length = 0;
  const es = await startGoldenStream();
  for (const f of frames) {
    es.pushRaw(f.data, f.id);
    await flush();
  }
  assert.equal(state(), 'speaking');
  assert.deepEqual(played(), [`/audio/${STREAM_RUN}_0.wav`]);
  assert.equal($('reply').children[0].textContent, STREAM_REPLY);
  endClip(); await flush();
  endClip(); await flush();
  assert.deepEqual(played(), [0, 1, 2].map((n) => `/audio/${STREAM_RUN}_${n}.wav`));
  endClip(); await flush();
  assert.equal(state(), 'idle');
});

await t('golden: the recorded history shows both turns oldest first, a divider and Play buttons', async () => {
  goldenHistory = G.history;
  plays.length = 0;
  $('repo').fire('change');
  await flush();
  const rows = $('history').children;
  assert.deepEqual(rows.map((r) => r.className), ['row', 'divider', 'row']);
  assert.equal(rows[0].children[1].textContent, `You: ${SAID}`);
  assert.equal(rows[0].children[2].children[0].textContent, PLAIN_REPLY);
  assert.match(rows[1].textContent, /^New conversation/);
  assert.equal(rows[2].children[2].children[0].textContent, STREAM_REPLY);
  rows[2].children[0].children[1].fire('click');
  await flush();
  assert.deepEqual(plays, [`/audio/${STREAM_RUN}.wav`]);
  endClip(); await flush();
  assert.equal(state(), 'idle');
});

const realUUID = crypto.randomUUID;
await t('golden: a lost plain turn finds its recorded history line by clientId', async () => {
  crypto.randomUUID = () => 'golden-plain';
  await useGolden('?stream=0');
  plays.length = 0;
  await record();
  const x = xhrs.at(-1);
  assert.equal(x.form.get('clientId'), 'golden-plain');
  x.upload.onload();
  x.onerror();
  await flush(); await flush();
  assert.equal(state(), 'speaking');
  assert.equal($('reply').children[0].textContent, PLAIN_REPLY);
  assert.deepEqual(plays, [`/audio/${PLAIN_RUN}.wav`]);
  endClip();
  assert.equal(state(), 'idle');
});

await t('golden: a stream turn whose events are gone finds its recorded line by clientId, plays the joined file', async () => {
  crypto.randomUUID = () => 'golden-stream';
  await useGolden('?stream=1');
  plays.length = 0;
  const es = await startGoldenStream();
  es.pushRaw(frames[0].data, frames[0].id);
  await flush();
  es.fail('CLOSED');
  await flush(); await flush();
  assert.equal($('reply').children[0].textContent, STREAM_REPLY);
  assert.deepEqual(plays, [`/audio/${STREAM_RUN}.wav`]);
  endClip(); await flush();
  assert.equal(state(), 'idle');
});
crypto.randomUUID = realUUID;
net.raw = null;
$('retry').fire('click');
await flush();

console.log(results.join('\n'));
process.exit(results.some((r) => r.startsWith('FAIL')) ? 1 : 0);
