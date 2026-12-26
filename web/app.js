// Voice to Repos: hold to talk, release to send, hear the reply.
// Every UI change goes through setState. Nothing from the server or Claude
// is ever parsed as HTML: rows are built with createElement and textContent.

import { ApiError, getHistory, getInfo, getRepos, newSession, openEvents, sendTurn } from './api.js?v=7';

const STATES = ['idle', 'recording', 'sending', 'thinking', 'speaking', 'error'];
const TYPES = ['audio/mp4', 'audio/webm;codecs=opus', 'audio/webm'];
const MIN_RECORDING_MS = 400;
const MAX_RECORDING_MS = 120000;
// The loudest point of an all-zero memo, as the server's ffmpeg reports it,
// is -91 dB; a quiet room is near -60 dB. At or below this, the mic sent
// digital silence: a muted or virtual input such as BlackHole.
const SILENT_MIC_DB = -90;
const FALLBACK_TURN_TIMEOUT_MS = 950000; // the server's WriteTimeout at the default settings
const CLIENT_MARGIN_MS = 30000;
const CATCH_UP_EVERY_MS = 5000;
const HISTORY_N = 50;
// After a reconnect, clips wait for the server's voice.caughtUp (P16, code
// review C2); a server that never sends it ends the hold this long after the
// stream opens.
const REPLAY_SAFETY_MS = 5000;
const AUDIO_PATH = /^\/audio\/[0-9A-Za-z_]+\.wav$/;
// 50 ms of silence, used once to let later replies play without a new tap.
const SILENT_WAV =
  'data:audio/wav;base64,' + 'UklGRkYDAABXQVZFZm10IBAAAAABAAEAQB8AAIA+AAACABAAZGF0YSIDAAAA' + 'A'.repeat(1068);

const $ = (id) => document.getElementById(id);
const el = {
  repo: $('repo'),
  newSession: $('new-session'),
  history: $('history'),
  main: document.querySelector('main'),
  transcript: $('transcript'),
  reply: $('reply'),
  note: $('note'),
  timing: $('timing'),
  status: $('status'),
  retry: $('retry'),
  stop: $('stop'),
  talk: $('talk'),
  player: $('player'),
};

let state = 'idle';
let turnTimeoutMs = FALLBACK_TURN_TIMEOUT_MS;
let repos = [];
let historyRepo = '';
let localAdds = 0; // rows this app added to the history list itself (review C6)
// pending is the turn being waited on:
// {repo, clientId, pressedAt, uploaded, done, lost, prev}, and for a
// stream turn also runId, es, lastEventId, segs, nextSeq, finished, muted.
let pending = null;
let playing = null; // the clip playing: {kind: 'reply'|'history', label?, turn?, seg?}
let streamOn = true; // P17: ?stream=0 turns streaming off on this phone, ?stream=1 back on
let audioTurn = null; // the stream turn whose segments may play

// ---------- state machine ----------

function setState(next, detail = {}) {
  if (!STATES.includes(next)) throw new Error(`unknown state ${next}`);
  state = next;
  document.body.dataset.state = next;
  render(detail);
  syncWakeLock();
}

function render(detail) {
  const repo = currentRepo();
  const text = {
    idle: detail.status ?? (repo ? idleHint() : ''),
    recording: detail.status ?? 'Recording… 0 s',
    sending: 'Sending…',
    thinking: detail.status ?? `Thinking in ${pendingRepo() || repo}…`,
    speaking: 'Speaking…',
    error: detail.status ?? 'Something went wrong',
  }[state];
  el.status.textContent = text;
  syncStop();
  el.talk.disabled = repos.length === 0;
  el.talk.querySelector('.talk-label').textContent =
    state === 'recording' ? 'Release to send' : 'Hold to talk';
}

function setStatus(text) {
  el.status.textContent = text;
}

// A mouse or trackpad means a desktop, which likely has a Space bar.
function idleHint() {
  const fine = typeof window.matchMedia === 'function' && window.matchMedia('(pointer: fine)').matches;
  return fine ? 'Hold to talk, or hold Space' : 'Hold to talk';
}

// Stop follows the clip, not the state: a history clip can play while a
// turn is still thinking (review C4).
function syncStop() {
  el.stop.hidden = !playing;
}

// ---------- timing marks (perf Task 1) ----------
// Each press gets a marks object of performance.now() times; it goes with
// the turn. With ?timing=1 (kept, ?timing=0 turns it off) the app shows one
// line of deltas under the reply and keeps the last TIMING_KEEP turns in
// localStorage "timings". Only deltas on this phone: never compare them with
// the mini's clock. The marks only record; they never change a state.
// micLive is the recorder's start event, not proof that sound flows yet;
// appReady counts from page load, not from the tap on the icon.

const TIMING_KEEP = 20;
const MARK_NAMES = ['press', 'micLive', 'release', 'recStop', 'uploaded', 'accepted', 'firstEvent', 'transcript',
  'firstText', 'firstAudioEvent', 'clipReady', 'firstPlay', 'done'];

function timingOn() {
  try {
    return localStorage.getItem('timing') === 'on';
  } catch {
    return false;
  }
}

function readTimingSetting() {
  try {
    const q = new window.URLSearchParams(window.location?.search || '').get('timing');
    if (q === '1') localStorage.setItem('timing', 'on');
    else if (q === '0') localStorage.removeItem('timing');
  } catch (err) {
    console.warn('timing:', err);
  }
}

// mark sets a mark once.
function mark(m, name) {
  if (m && m[name] === undefined) m[name] = performance.now();
}

// rel gives each mark as whole ms after the press.
function rel(m) {
  const out = {};
  for (const k of MARK_NAMES) if (m[k] !== undefined) out[k] = Math.round(m[k] - m.press);
  return out;
}

function span(m, a, b) {
  return m[a] !== undefined && m[b] !== undefined ? Math.round(m[b] - m[a]) : null;
}

function timingLine(m) {
  const parts = [
    ['mic', span(m, 'press', 'micLive')],
    ['upload', span(m, 'recStop', 'uploaded')],
    ['transcript', span(m, 'uploaded', 'transcript')],
    ['first text', span(m, 'transcript', 'firstText')],
    ['first sound', span(m, 'release', 'firstPlay')],
  ].filter(([, v]) => v !== null);
  return parts.length ? `${parts.map(([k, v]) => `${k} ${v}`).join(' · ')} ms` : '';
}

let shownMarks = null; // the marks of the answer on screen, whose line may be drawn
let appReadyDone = false;

// keepTiming stores a turn's marks, in place if they are kept already, so
// the list stays in the order each turn was first kept (a stream turn's
// first sound can come before its end). An entry with no outcome is a turn
// still running, or cut off when the app closed.
function keepTiming(m) {
  let list = [];
  try {
    list = JSON.parse(localStorage.getItem('timings') || '[]');
    if (!Array.isArray(list)) list = [];
  } catch {
    list = [];
  }
  const entry = { at: Date.now(), repo: m.repo, clientId: m.clientId, outcome: m.outcome, ...rel(m) };
  const i = list.findIndex((e) => e && e.clientId === m.clientId);
  if (i >= 0) list[i] = { ...entry, at: list[i].at };
  else list.push(entry);
  localStorage.setItem('timings', JSON.stringify(list.slice(-TIMING_KEEP)));
}

// reportTiming keeps a turn's marks and, when show is true (its answer is
// the one on screen), draws its line. It runs at the turn's end and again
// when its first clip starts, which can come later. Marks only record: a
// failure here (storage full or blocked) never reaches the turn.
function reportTiming(m, show) {
  if (!m) return;
  try {
    if (!timingOn()) return;
    console.info('timing', m.clientId, m.outcome || '', rel(m));
    keepTiming(m);
    if (!show) return;
    el.timing.textContent = timingLine(m);
    el.timing.hidden = !el.timing.textContent;
  } catch (err) {
    console.warn('timing:', err);
  }
}

// reportAppReady runs once per page load, at the first start() that loads
// the repos.
function reportAppReady() {
  if (appReadyDone) return;
  appReadyDone = true;
  try {
    if (!timingOn()) return;
    const ms = Math.round(performance.now());
    console.info('timing appReady', ms);
    localStorage.setItem('timingAppReady', String(ms));
    if (!pending) {
      el.timing.textContent = `app ready ${ms} ms`;
      el.timing.hidden = false;
    }
  } catch (err) {
    console.warn('timing:', err);
  }
}

// ---------- screen wake lock (Task 5) ----------
// Held from recording until the app is idle again, so the screen does not
// lock during a long turn. iOS drops it whenever the app is hidden, so it
// is asked for again on return. Works in home-screen apps from iOS 18.4.

let wakeLock = null;
let wakeLockPending = false;

function wantLock() {
  return state !== 'idle' && state !== 'error';
}

async function syncWakeLock() {
  if (!('wakeLock' in navigator)) return;
  if (wantLock()) {
    if (wakeLock || wakeLockPending || document.visibilityState !== 'visible') return;
    wakeLockPending = true;
    try {
      const sentinel = await navigator.wakeLock.request('screen');
      sentinel.addEventListener('release', () => {
        if (wakeLock === sentinel) wakeLock = null;
      });
      wakeLock = sentinel;
      if (!wantLock()) releaseWakeLock(); // the turn ended while we waited
    } catch (err) {
      console.info('wake lock not available:', err);
    } finally {
      wakeLockPending = false;
    }
  } else {
    releaseWakeLock();
  }
}

function releaseWakeLock() {
  const s = wakeLock;
  wakeLock = null;
  if (s) s.release().catch(() => {});
}

// ---------- repos ----------

function currentRepo() {
  return el.repo.value || '';
}

async function start() {
  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('sw.js').catch((err) => console.warn('service worker:', err));
  }
  el.retry.hidden = true;
  readStreamSetting();
  readTimingSetting();
  setState('idle', { status: 'Loading…' });
  try {
    const info = await getInfo();
    if (info && info.turnTimeoutMs > 0) turnTimeoutMs = info.turnTimeoutMs;
  } catch (err) {
    console.warn('info:', err); // keep the fallback wait
  }
  try {
    repos = (await getRepos()) || [];
  } catch (err) {
    repos = [];
    el.retry.hidden = false;
    setState('error', { status: errorText(err) });
    return;
  }
  el.repo.replaceChildren(
    ...repos.map((r) => {
      const o = document.createElement('option');
      o.value = r.id;
      o.textContent = r.id;
      return o;
    }),
  );
  const saved = localStorage.getItem('repo');
  if (repos.some((r) => r.id === saved)) el.repo.value = saved;
  else if (repos.length > 0) el.repo.value = repos[0].id;
  el.repo.disabled = repos.length === 0;
  el.newSession.disabled = repos.length === 0;
  setState('idle', { status: repos.length === 0 ? 'No repos in the server config' : undefined });
  reportAppReady();
  loadHistory();
}

function readStreamSetting() {
  const q = new window.URLSearchParams(window.location?.search || '').get('stream');
  if (q === '0') localStorage.setItem('stream', 'off');
  else if (q === '1') localStorage.removeItem('stream');
  streamOn = localStorage.getItem('stream') !== 'off' && typeof window.EventSource === 'function';
}

// repoByPointer: the last input on the repo list was a mouse or a touch.
let repoByPointer = false;
el.repo.addEventListener('pointerdown', () => { repoByPointer = true; });
el.repo.addEventListener('keydown', () => { repoByPointer = false; });

el.repo.addEventListener('change', () => {
  localStorage.setItem('repo', currentRepo());
  clearTurnView();
  // A stream turn's text keeps coming; show it labelled with its repo (review C5).
  if (pending && !pending.done && pending.runId && !micBusy()) redrawStream(pending);
  if (state === 'idle' || state === 'error') setState('idle');
  loadHistory();
  // A mouse pick leaves focus here, and Space in a <select> is not taken:
  // without this, hold-Space would not record after each repo change.
  // A keyboard user keeps focus, so the arrow keys go on working.
  if (repoByPointer) el.repo.blur();
});

el.retry.addEventListener('click', () => start());

// ---------- history (Task 6) ----------

async function loadHistory() {
  const repo = currentRepo();
  if (!repo) return;
  historyRepo = repo;
  const addsBefore = localAdds;
  let evs;
  try {
    evs = await getHistory(repo, HISTORY_N);
  } catch (err) {
    if (repo === currentRepo() && !micBusy() && (state === 'idle' || state === 'error')) setStatus(`History: ${errorText(err)}`);
    return;
  }
  if (repo !== currentRepo()) return; // picked another repo meanwhile
  // A row added while this load was out may be missing from its answer, so
  // ask again rather than drop that row (review C6).
  if (localAdds !== addsBefore) {
    loadHistory();
    return;
  }
  el.history.replaceChildren();
  for (const ev of (evs || []).slice().reverse()) addHistoryRow(ev, false);
  scrollToEnd();
}

function scrollToEnd() {
  el.main.scrollTop = el.main.scrollHeight;
}

function timeText(ms) {
  if (!ms) return '';
  const d = new Date(ms);
  const sameDay = d.toDateString() === new Date().toDateString();
  return sameDay
    ? d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
    : d.toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}

function isReset(ev) {
  return ev.type === 'CUSTOM' && ev.name === 'voice.sessionReset';
}

// addHistoryRow adds one AG-UI event at the bottom. Unknown types are skipped.
function addHistoryRow(ev, scroll = true) {
  if (!ev || typeof ev !== 'object') return;
  const li = document.createElement('li');
  if (isReset(ev)) {
    li.className = 'divider';
    li.textContent = `New conversation ${timeText(ev.timestamp)}`.trim();
  } else if (ev.type === 'RUN_FINISHED' && ev.result) {
    li.className = 'row';
    const r = ev.result;
    li.append(rowMeta(ev.timestamp, r.audio));
    if (r.transcript) li.append(textLine('you', `You: ${r.transcript}`));
    const answer = document.createElement('div');
    answer.className = 'answer';
    renderReply(answer, r.reply || '');
    answer.addEventListener('click', () => li.classList.toggle('open'));
    li.append(answer);
    if (r.note && r.note !== 'no speech') li.append(textLine('warn', r.note));
  } else if (ev.type === 'RUN_ERROR') {
    li.className = 'row error';
    const md = ev.metadata || {};
    li.append(rowMeta(ev.timestamp, ''));
    if (md.transcript) li.append(textLine('you', `You: ${md.transcript}`));
    const answer = document.createElement('div');
    answer.className = 'answer';
    answer.append(textLine('text', [ev.code, ev.message].filter(Boolean).join(': ')));
    answer.addEventListener('click', () => li.classList.toggle('open'));
    li.append(answer);
  } else {
    return;
  }
  el.history.append(li);
  if (scroll) scrollToEnd();
}

// addLocalRow adds a row this app knows about before history does: a
// turn's answer or a new conversation.
function addLocalRow(repo, ev) {
  if (repo !== historyRepo) return;
  localAdds++;
  addHistoryRow(ev);
}

function rowMeta(ts, audioName) {
  const meta = document.createElement('div');
  meta.className = 'meta';
  const time = document.createElement('span');
  time.textContent = timeText(ts);
  meta.append(time);
  if (audioName) {
    const play = document.createElement('button');
    play.type = 'button';
    play.className = 'play';
    play.textContent = 'Play';
    play.addEventListener('click', (e) => {
      e.stopPropagation();
      muteReplies(); // the turn's state stays (review C4)
      playAudio(`/audio/${encodeURIComponent(audioName)}`, { kind: 'history', label: play });
    });
    meta.append(play);
  }
  return meta;
}

function textLine(cls, text) {
  const p = document.createElement('p');
  p.className = cls;
  p.textContent = text;
  return p;
}

// renderReply shows Claude's reply as plain text with ``` code blocks kept
// as <pre>. No HTML from the reply is ever interpreted.
function renderReply(container, text) {
  container.replaceChildren();
  const parts = text.split(/^```[^\n]*\n?/m);
  parts.forEach((part, i) => {
    if (i % 2 === 1) {
      const pre = document.createElement('pre');
      pre.textContent = part.replace(/\n$/, '');
      container.append(pre);
    } else if (part.trim() !== '') {
      container.append(textLine('text', part.trim()));
    }
  });
}

el.newSession.addEventListener('click', async () => {
  const repo = currentRepo();
  if (!repo) return;
  if (!confirm(`Start a new conversation for ${repo}?`)) return;
  try {
    await newSession(repo);
    addLocalRow(repo, { type: 'CUSTOM', name: 'voice.sessionReset', timestamp: Date.now() });
    if (state === 'idle' || state === 'error') setState('idle', { status: 'New conversation started' });
  } catch (err) {
    if (state === 'idle' || state === 'error') setState('error', { status: errorText(err) });
    else setStatus(errorText(err));
  }
});

// ---------- the current turn's view ----------

function clearTurnView() {
  shownMarks = null;
  el.timing.hidden = true;
  el.transcript.hidden = true;
  el.reply.hidden = true;
  el.note.hidden = true;
  el.reply.replaceChildren();
}

// showTranscript labels an answer from a repo other than the one picked
// now, so repo A's answer never reads as repo B's (review C5).
function showTranscript(t, repo) {
  const other = repo && repo !== currentRepo() ? repo : '';
  let text = t ? `You: ${t}` : '';
  if (other) text = t ? `In ${other}. ${text}` : `Answer from ${other}`;
  el.transcript.textContent = text;
  el.transcript.hidden = !text;
}

function showReply(text, note, audioMissing, micWarning = '') {
  renderReply(el.reply, text || '');
  el.reply.hidden = !text;
  const notes = [];
  if (micWarning) notes.push(micWarning);
  if (audioMissing) notes.push('(no audio)');
  if (note && note.includes('not saved to history')) notes.push('Not saved to history, so the next message starts a new conversation.');
  el.note.textContent = notes.join(' ');
  el.note.hidden = notes.length === 0;
}

function errorText(err) {
  if (!(err instanceof ApiError)) return String(err && err.message ? err.message : err);
  if (err.status === 403) {
    // The server's own 403 reasons (security review S1 and S2) need other
    // steps than a refused login does.
    if (err.message === 'unknown host') return 'Open the app at 127.0.0.1, localhost or its ts.net name';
    if (err.message.includes('allowed_logins is empty')) return 'Add your Tailscale login to allowed_logins on the server, or open the app straight at 127.0.0.1 with no proxy';
    if (err.message === 'cross-site request refused') return 'Open the app from its own address';
    return 'This Tailscale login is not allowed';
  }
  if (err.status === 503) return 'The server is restarting';
  if (err.status === 409) return 'Still working on the last one';
  const prefix = {
    upload: "Couldn't send",
    convert: "Couldn't read the recording",
    stt: 'Transcribe failed',
    claude: 'Claude failed',
    network: "Can't reach the mini (is Tailscale on?)",
  }[err.stage];
  return prefix ? `${prefix}: ${err.message}` : err.message;
}

// ---------- recording (Task 4) ----------

let pressing = false;
let pressSeq = 0; // counts presses, so a mic that opens late for an old press is closed
let micStream = null;
let recorder = null;
let chunks = [];
let recStartedAt = 0;
let recTimer = 0;
let discardRecording = false;
let audioUnlocked = false;
let pressMarks = null; // the marks of the press that owns the button
let pressSource = ''; // 'pointer' or 'key': only that input ends the press
let spaceHeld = false; // Space started the press and is not up yet
let userReleased = false; // the finger or key came up (not a blur or a prompt)

// micBusy is true from a press until its recording has been handed off.
// An answer that lands then goes to history only, so it never plays over
// the new recording or changes its state (review C3).
function micBusy() {
  return pressing || recorder !== null || state === 'recording';
}

// settle ends a press that sent nothing. If an earlier turn is still being
// waited on, the screen goes back to it rather than to idle (review C3).
// backToTurn redraws what a press with no recording covered up. An upload
// still going keeps its "Sending…" (that state shows no status text).
function backToTurn(status) {
  if (state === 'sending') setState('sending');
  else settle('idle', status);
}

function settle(next, status) {
  if (pending && !pending.done) {
    const wait = `Thinking in ${pending.repo}…`;
    const sep = /[.!?…]$/.test(status || '') ? ' ' : '. ';
    setState('thinking', { status: status ? `${status}${sep}${wait}` : wait });
    // The press cleared the view; a stream turn's text so far comes back.
    if (pending.runId) redrawStream(pending);
    return;
  }
  setState(next, { status });
}

function pickType() {
  if (typeof MediaRecorder === 'undefined') return null;
  return TYPES.find((t) => MediaRecorder.isTypeSupported(t)) ?? '';
}

function closeMic(stream) {
  if (stream) for (const t of stream.getTracks()) t.stop();
}

el.talk.addEventListener('touchstart', (e) => e.preventDefault(), { passive: false });
el.talk.addEventListener('contextmenu', (e) => e.preventDefault());

el.talk.addEventListener('pointerdown', (e) => {
  if (e.button !== 0) return;
  startPress(e.pointerId);
});

// startPress opens the mic and starts a recording. pointerId is null for
// the Space bar.
async function startPress(pointerId) {
  if (pressing || recorder) return;
  const repo = currentRepo();
  if (!repo) return;
  const mimeType = pickType();
  if (mimeType === null || !navigator.mediaDevices?.getUserMedia) {
    settle('error', 'This browser cannot record audio');
    return;
  }
  pressing = true;
  userReleased = false;
  pressSource = pointerId === null ? 'key' : 'pointer';
  const press = ++pressSeq;
  const marks = { press: performance.now(), repo };
  pressMarks = marks;
  if (pointerId !== null) {
    try {
      el.talk.setPointerCapture(pointerId);
    } catch {
      // capture is a nicety; recording still works without it
    }
  }
  // A turn still being waited on is kept: it is replaced only when this
  // press actually sends a recording (review C3).
  stopAudio();
  // The mic can take seconds to open (a Continuity iPhone mic took 4-5 s):
  // words said before "Recording" shows are lost.
  setStatus('Opening microphone…');

  const askedAt = performance.now();
  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true },
    });
  } catch (err) {
    if (press !== pressSeq) return; // a newer press owns the button now
    pressing = false;
    settle('error', `Microphone: ${err.message || err.name}`);
    return;
  }
  const mic = describeMic(stream, performance.now() - askedAt);
  if (press !== pressSeq) {
    // Released and pressed again before this press's mic opened.
    closeMic(stream);
    return;
  }
  if (!pressing) {
    // Released (or the permission prompt took the touch) before the mic
    // opened. Only a real release gets the hint; a prompt is not the user's fault.
    closeMic(stream);
    backToTurn(userReleased ? 'Released before the mic opened. Hold until "Recording" shows.' : undefined);
    return;
  }
  micStream = stream;
  chunks = [];
  discardRecording = false;
  try {
    recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
  } catch (err) {
    closeMic(stream);
    micStream = null;
    pressing = false;
    settle('error', `Recorder: ${err.message}`);
    return;
  }
  recorder.addEventListener('dataavailable', (ev) => {
    if (ev.data && ev.data.size > 0) chunks.push(ev.data);
  });
  recorder.addEventListener('start', () => mark(marks, 'micLive'));
  recorder.addEventListener('stop', () => onRecorderStop(repo, marks, mic));
  recorder.start();
  recStartedAt = performance.now();
  clearInterval(recTimer);
  recTimer = setInterval(() => {
    const ms = performance.now() - recStartedAt;
    if (state === 'recording') setStatus(`Recording… ${Math.floor(ms / 1000)} s`);
    if (ms >= MAX_RECORDING_MS) {
      mark(marks, 'release'); // the limit ended it, not the finger
      stopRecording();
    }
  }, 250);
  clearTurnView();
  setState('recording');
}

// describeMic logs which input the browser opened and returns its name.
// The browser picks the input, not macOS: a virtual one sends only zeros.
function describeMic(stream, openMs) {
  const track = stream.getAudioTracks?.()[0];
  const settings = track?.getSettings?.() || {};
  const label = track?.label || '';
  console.info('mic', {
    label,
    openMs: Math.round(openMs),
    muted: track?.muted,
    sampleRate: settings.sampleRate,
    channelCount: settings.channelCount,
  });
  return { label };
}

function unlockAudio() {
  if (audioUnlocked) return;
  // Called from pointerup, which iOS counts as the user gesture.
  const a = el.player;
  a.src = SILENT_WAV;
  const p = a.play();
  if (p && p.then) {
    p.then(() => {
      a.pause();
      audioUnlocked = true;
    }).catch(() => {});
  }
}

function release(byUser = false) {
  if (pressing && byUser) userReleased = true;
  if (pressing) mark(pressMarks, 'release');
  // No recorder: released while the mic still opens (or its prompt waits),
  // so drop "Opening microphone…"; or released after the time limit already
  // sent the recording, so show the turn it is waiting on.
  const opening = pressing && !recorder;
  pressing = false;
  stopRecording();
  if (opening) backToTurn();
}

el.talk.addEventListener('pointerup', () => {
  unlockAudio();
  releasePointer(true);
});
el.talk.addEventListener('pointercancel', () => releasePointer());
el.talk.addEventListener('lostpointercapture', () => releasePointer());

// A tap on the button does not end a Space press.
function releasePointer(byUser = false) {
  if (pressing && pressSource !== 'pointer') return;
  release(byUser);
}

// ---------- Space bar: hold to talk on a desktop ----------

// spaceKey is a plain Space press that the app takes. Space in a form
// field keeps its own job there.
function spaceKey(e) {
  if (e.code !== 'Space' && e.key !== ' ') return false;
  if (e.ctrlKey || e.metaKey || e.altKey) return false;
  const t = e.target;
  if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName || ''))) return false;
  return true;
}

document.addEventListener('keydown', (e) => {
  if (!spaceKey(e)) return;
  e.preventDefault(); // no page scroll, no click on a focused button
  if (e.repeat || spaceHeld || pressing || recorder) return;
  spaceHeld = true;
  unlockAudio(); // keydown counts as a user gesture, keyup does not
  startPress(null);
});

// Any Space keyup ends a held Space press, whatever the modifiers or the
// target: with Option down at release, a filtered keyup would leave the
// recording running to the time limit.
// macOS sends no keyup for a key let go while Cmd is down: hold Space,
// press Cmd, let go of Space. The Cmd keyup then ends the press.
document.addEventListener('keyup', (e) => {
  if (e.key === 'Meta' && spaceHeld) {
    releaseSpace(true);
    return;
  }
  if (e.code !== 'Space' && e.key !== ' ') return;
  if (!spaceHeld) return;
  e.preventDefault();
  releaseSpace(true);
});

// The keyup never comes when the window loses focus with Space held.
window.addEventListener('blur', () => releaseSpace());

function releaseSpace(byUser = false) {
  if (!spaceHeld) return;
  spaceHeld = false;
  if (pressSource === 'key') release(byUser);
}

function stopRecording() {
  clearInterval(recTimer);
  if (recorder && recorder.state === 'recording') recorder.stop(); // only once
}

function onRecorderStop(repo, marks, mic) {
  mark(marks, 'recStop');
  const type = recorder.mimeType || 'audio/mp4';
  const blob = new Blob(chunks, { type });
  const ms = performance.now() - recStartedAt;
  console.info('recording', { type, bytes: blob.size, ms: Math.round(ms) });
  recorder = null;
  chunks = [];
  closeMic(micStream); // before any reply plays (iOS earpiece bug)
  micStream = null;
  if (discardRecording) {
    settle('idle', 'Recording stops if the app is closed');
    return;
  }
  if (ms < MIN_RECORDING_MS || blob.size === 0) {
    const how = pressSource === 'key' ? 'Hold Space while you speak' : 'Hold to talk (hold the button while you speak)';
    settle('idle', pending && !pending.done ? 'Too short to send' : how);
    return;
  }
  sendRecording(repo, blob, type, marks, mic);
}

// ---------- sending a turn (Tasks 3 and 5) ----------

function pendingRepo() {
  return pending ? pending.repo : '';
}

function newClientId() {
  if (window.crypto.randomUUID) return window.crypto.randomUUID();
  const b = window.crypto.getRandomValues(new Uint8Array(16));
  return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
}

function sendRecording(repo, blob, type, marks = null, mic = null) {
  // The turn being waited on, if any, stays known as prev: if this send is
  // refused because that turn is still running, the screen goes back to it.
  const prev = pending && !pending.done ? pending : null;
  const turn = {
    repo,
    clientId: newClientId(),
    pressedAt: Date.now(),
    uploaded: false,
    done: false,
    lost: false,
    prev,
    marks,
    mic,
  };
  if (marks) marks.clientId = turn.clientId;
  if (prev) stopCatchUp();
  pending = turn;
  setState('sending');
  sendTurn(repo, blob, type, {
    clientId: turn.clientId,
    timeoutMs: turnTimeoutMs + CLIENT_MARGIN_MS,
    stream: streamOn,
    onUploaded: () => {
      mark(turn.marks, 'uploaded');
      turn.uploaded = true;
      if (pending === turn && state === 'sending') setState('thinking');
    },
  }).then(
    (resp) => {
      // A full answer is a plain turn, even when a stream was asked for.
      if (resp && typeof resp.runId === 'string' && !('reply' in resp)) {
        mark(turn.marks, 'accepted'); // the 202; a plain turn has none
        turnStreaming(turn, resp.runId);
      } else turnAnswered(turn, resp);
    },
    (err) => turnFailed(turn, err),
  );
}

// finishTurn marks a turn done. It returns true when the turn owns the
// screen and may show its answer: it is the one being waited on and no
// press is recording over it. outcome (finished, error, refused, timeout)
// goes with the turn's timing marks; only a finished turn gets a done mark
// and a timing line.
function finishTurn(turn, outcome = 'finished') {
  const first = !turn.done;
  turn.done = true;
  turn.prev = null;
  let mine = false;
  if (pending === turn) {
    pending = null;
    stopCatchUp();
    mine = !micBusy(); // when false, the answer is in history; the press goes on
  }
  // After the bookkeeping, so the turn has ended whatever the marks do.
  if (first && turn.marks) {
    if (outcome === 'finished') mark(turn.marks, 'done');
    turn.marks.outcome = outcome;
    const show = mine && outcome === 'finished';
    if (show) shownMarks = turn.marks;
    reportTiming(turn.marks, show);
  }
  return mine;
}

function showAnswer(turn, r, play = true) {
  showTranscript(r.transcript, turn.repo);
  showReply(r.reply, r.note, !r.audio, micWarning(turn, r));
  if (r.audio && play) playAudio(`/audio/${encodeURIComponent(r.audio)}`, { kind: 'reply', marks: turn.marks });
  else setState('idle');
}

// micWarning logs the memo's level and names the mic when it sent only
// digital silence, so the fix (pick another mic) is clear.
function micWarning(turn, r) {
  const db = r.maxVolumeDb;
  if (typeof db !== 'number') return '';
  console.info('level', turn.clientId, db, r.note || '');
  // joinNote can add more after it: "no speech; no audio: …".
  if ((r.note || '').split('; ')[0] !== 'no speech' || db > SILENT_MIC_DB) return '';
  const name = turn.mic?.label ? `Your mic "${turn.mic.label}"` : 'Your mic';
  return `${name} sent only silence. Choose another mic in the browser's site settings.`;
}

function showFailure(turn, transcript, err) {
  if (transcript || turn.repo !== currentRepo()) showTranscript(transcript, turn.repo);
  setState('error', { status: errorText(err) });
}

function turnAnswered(turn, resp) {
  if (turn.done) return;
  const name = resp.audioUrl ? resp.audioUrl.replace(/^\/audio\//, '') : '';
  const result = { transcript: resp.transcript, reply: resp.reply, audio: name, note: resp.note,
    maxVolumeDb: resp.maxVolumeDb, clientId: turn.clientId };
  addLocalRow(turn.repo, { type: 'RUN_FINISHED', timestamp: Date.now(), runId: resp.runId, result });
  if (!finishTurn(turn)) return;
  showAnswer(turn, result);
}

function turnFailed(turn, err) {
  if (turn.done) return;
  const api = err instanceof ApiError;
  if (api && err.stage === 'network') {
    if (turn.uploaded) {
      // The mini has the recording and runs the turn to the end, so the
      // answer will show up in history (review P10).
      turn.lost = true;
      if (pending === turn) startCatchUp(turn);
      return;
    }
    if (!finishTurn(turn, 'error')) return;
    setState('error', { status: `Couldn't send: ${errorText(err)}` });
    return;
  }
  // Refused because the earlier turn in this repo is still running: go back
  // to waiting on that one (review C3).
  const prev = turn.prev;
  if (api && err.status === 409 && pending === turn && prev && !prev.done) {
    turn.done = true;
    turn.prev = null;
    pending = prev;
    if (turn.marks) {
      turn.marks.outcome = 'refused';
      reportTiming(turn.marks, false); // kept, never drawn: prev has the screen
    }
    if (!micBusy()) {
      setState('thinking', { status: errorText(err) });
      if (prev.runId) redrawStream(prev);
    }
    if (prev.lost) startCatchUp(prev);
    return;
  }
  if (api && err.runId) {
    addLocalRow(turn.repo, {
      type: 'RUN_ERROR',
      timestamp: Date.now(),
      code: err.stage,
      message: err.message,
      metadata: { transcript: err.transcript, clientId: turn.clientId },
    });
  }
  if (!finishTurn(turn, api && err.status === 409 ? 'refused' : 'error')) return;
  if (api && err.status === 409) {
    if (err.transcript) showTranscript(err.transcript, turn.repo);
    setState('idle', { status: errorText(err) });
    return;
  }
  showFailure(turn, api ? err.transcript : '', err);
}

// ---------- catching up on a lost turn (review P10) ----------
// The answer is found by the clientId the app sent with the turn, which the
// server writes into the turn's history line (review C2), so neither
// clock nor a history reload can make it miss or take another turn's line.

let catchUpTimer = 0;
let catchUpTurn = null;
let catchUpBusy = false;

function startCatchUp(turn) {
  if (catchUpTurn === turn) return;
  stopCatchUp();
  catchUpTurn = turn;
  // A stream turn's clip may still be playing; it keeps the speaking state.
  if (!micBusy() && state !== 'speaking') setState('thinking', { status: `Waiting for the answer in ${turn.repo}…` });
  catchUpTimer = setInterval(catchUpTick, CATCH_UP_EVERY_MS);
  catchUpTick();
}

function stopCatchUp() {
  clearInterval(catchUpTimer);
  catchUpTimer = 0;
  catchUpTurn = null;
}

async function catchUpTick() {
  const turn = catchUpTurn;
  if (!turn || catchUpBusy) return;
  if (turn.done || pending !== turn) {
    stopCatchUp();
    return;
  }
  if (Date.now() - turn.pressedAt > turnTimeoutMs) {
    if (turn.runId) {
      closeStream(turn);
      mute(turn);
    }
    if (!finishTurn(turn, 'timeout')) return;
    setState('error', { status: 'No answer yet. Check history later' });
    return;
  }
  catchUpBusy = true;
  let evs;
  try {
    evs = await getHistory(turn.repo, 10);
  } catch {
    return; // still unreachable; try again next tick
  } finally {
    catchUpBusy = false;
  }
  if (catchUpTurn !== turn || turn.done) return;
  const ev = (evs || []).find(
    (e) =>
      (e.type === 'RUN_FINISHED' && e.result?.clientId === turn.clientId) ||
      (e.type === 'RUN_ERROR' && e.metadata?.clientId === turn.clientId),
  );
  if (!ev) return;
  if (turn.runId) {
    // A stream turn ends as its own last event would have ended it, so its
    // stream closes and its queued clips play on or are dropped.
    if (ev.type === 'RUN_FINISHED') streamFinished(turn, ev, true);
    else streamFailed(turn, ev);
    return;
  }
  addLocalRow(turn.repo, ev);
  if (!finishTurn(turn, ev.type === 'RUN_FINISHED' ? 'finished' : 'error')) return;
  if (ev.type === 'RUN_FINISHED') {
    showAnswer(turn, ev.result || {});
  } else {
    const md = ev.metadata || {};
    showFailure(turn, md.transcript, new ApiError(ev.message || 'failed', { stage: ev.code || '' }));
  }
}

// ---------- stream turns (Phase 3) ----------
// The server answers 202 {runId}; the turn's AG-UI events then come over
// an EventSource: text as it is written, and each spoken part as a clip,
// played strictly in seq order while Claude goes on working.

function owns(turn) {
  return pending === turn && !micBusy();
}

function turnStreaming(turn, runId) {
  if (turn.done) return;
  Object.assign(turn, {
    runId,
    es: null,
    lastEventId: -1,
    gotEvent: false,
    segs: new Map(),
    nextSeq: 0,
    played: 0,
    finished: false,
    muted: false,
    holding: false,
    holdTimer: 0,
    transcript: '',
    msgId: '',
    msgText: '',
    tools: new Map(),
  });
  // A press or a newer send has the screen: the turn is muted. A history
  // clip already playing does not mute it: the newest wins, so the reply's
  // first clip stops that clip and plays, and a history Play after the 202
  // mutes the reply (code review C3).
  if (owns(turn)) audioTurn = turn;
  else turn.muted = true;
  openStream(turn, -1);
  // An EventSource retries for ever; give up as a plain turn would.
  setTimeout(() => {
    if (turn.done || turn.finished) return;
    closeStream(turn);
    streamLost(turn);
  }, turnTimeoutMs + CLIENT_MARGIN_MS);
}

function openStream(turn, after) {
  const es = openEvents(turn.runId, after);
  turn.es = es;
  turn.gotEvent = false;
  es.onmessage = (e) => {
    if (turn.es === es) onStreamMessage(turn, e);
  };
  es.onopen = () => {
    if (turn.es === es) holdSafety(turn); // the missed events follow, then voice.caughtUp
  };
  es.onerror = () => {
    if (turn.es !== es) return;
    // CONNECTING: the browser is retrying with Last-Event-ID by itself.
    if (es.readyState !== window.EventSource.CLOSED) return;
    turn.es = null;
    if (!turn.finished && !turn.done) streamLost(turn);
  };
}

function closeStream(turn) {
  if (!turn.es) return;
  turn.es.close();
  turn.es = null;
}

// streamLost: an expired turn (404), a 204 or a refused connect. The
// clientId catch-up finds the answer, also for a turn still running.
function streamLost(turn) {
  turn.lost = true;
  if (pending === turn) startCatchUp(turn);
}

function onStreamMessage(turn, e) {
  if (turn.done || turn.finished) return;
  let ev;
  try {
    ev = JSON.parse(e.data);
  } catch {
    return;
  }
  if (!ev || typeof ev !== 'object') return;
  // voice.caughtUp has no id of its own; the browser hands it the last
  // event's id, so it must not go through the check for repeats.
  if (ev.type === 'CUSTOM' && ev.name === 'voice.caughtUp') {
    turn.gotEvent = true;
    if (catchUpTurn === turn) stopCatchUp(); // live again
    if (turn.holding) endHold(turn);
    return;
  }
  const id = Number.parseInt(e.lastEventId, 10);
  if (Number.isInteger(id)) {
    if (id <= turn.lastEventId) return; // seen already
    turn.lastEventId = id;
  }
  turn.gotEvent = true;
  if (catchUpTurn === turn) stopCatchUp(); // live again
  mark(turn.marks, 'firstEvent');
  switch (ev.type) {
    case 'CUSTOM':
      if (ev.name === 'voice.transcript') {
        mark(turn.marks, 'transcript');
        turn.transcript = String(ev.value?.text ?? '');
        if (owns(turn)) showTranscript(turn.transcript, turn.repo);
      } else if (ev.name === 'voice.audio') {
        mark(turn.marks, 'firstAudioEvent');
        addSegment(turn, ev.value);
      }
      break;
    case 'TEXT_MESSAGE_START':
      // A new message (after a tool call) replaces the text shown so far.
      turn.msgId = String(ev.messageId ?? '');
      turn.msgText = '';
      drawText(turn);
      break;
    case 'TEXT_MESSAGE_CONTENT':
      if (ev.messageId && turn.msgId && ev.messageId !== turn.msgId) break;
      if (ev.delta) mark(turn.marks, 'firstText');
      turn.msgText += String(ev.delta ?? '');
      drawText(turn);
      break;
    case 'TOOL_CALL_START':
      turn.tools.set(ev.toolCallId, { name: String(ev.toolCallName ?? ''), args: '' });
      toolStatus(turn, `Using ${ev.toolCallName || 'a tool'}…`);
      break;
    case 'TOOL_CALL_ARGS': {
      const t = turn.tools.get(ev.toolCallId);
      if (t && t.args.length < 4096) t.args += String(ev.delta ?? '');
      break;
    }
    case 'TOOL_CALL_END': {
      const t = turn.tools.get(ev.toolCallId);
      if (t) toolStatus(turn, toolText(t.name, t.args));
      break;
    }
    case 'RUN_FINISHED':
      streamFinished(turn, ev);
      break;
    case 'RUN_ERROR':
      streamFailed(turn, ev);
      break;
    default:
      break; // RUN_STARTED, steps and anything new
  }
}

let drawQueued = false;

// drawText renders the reply at most once per frame: a reply can be a
// thousand deltas.
function drawText(turn) {
  if (!owns(turn) || drawQueued) return;
  drawQueued = true;
  const raf = window.requestAnimationFrame || ((f) => setTimeout(f, 16));
  raf(() => {
    drawQueued = false;
    const t = pending;
    if (!t || !t.runId || !owns(t)) return;
    renderReply(el.reply, t.msgText);
    el.reply.hidden = !t.msgText;
  });
}

function redrawStream(turn) {
  showTranscript(turn.transcript, turn.repo);
  drawText(turn);
}

function baseName(p) {
  return String(p).split('/').filter(Boolean).pop() || String(p);
}

function cut(s, n) {
  s = String(s);
  return s.length > n ? `${s.slice(0, n)}…` : s;
}

// toolText says what a tool call does, from its arguments when they parse.
function toolText(name, argsJSON) {
  let a = {};
  try {
    a = JSON.parse(argsJSON) || {};
  } catch {
    // arguments cut at 2 KB or not JSON
  }
  if (typeof a.file_path === 'string') {
    const verb = { Read: 'Reading', Edit: 'Editing', MultiEdit: 'Editing', Write: 'Writing' }[name] || `${name}:`;
    return `${verb} ${baseName(a.file_path)}…`;
  }
  if (typeof a.pattern === 'string') return `Searching for ${cut(a.pattern, 40)}…`;
  if (typeof a.command === 'string') return `Running ${cut(a.command, 40)}…`;
  return `Using ${name || 'a tool'}…`;
}

function toolStatus(turn, text) {
  turn.toolText = text;
  if (owns(turn) && state === 'thinking') setStatus(text);
}

function addSegment(turn, v) {
  if (!v || !Number.isInteger(v.seq) || typeof v.url !== 'string' || !AUDIO_PATH.test(v.url)) return;
  if (turn.segs.has(v.seq)) return;
  const seg = { seq: v.seq, url: v.url, src: '', ready: false };
  turn.segs.set(v.seq, seg);
  if (turn.muted) return;
  // Fetch at once, so a clip never waits on the network after the last.
  fetch(v.url)
    .then((r) => {
      if (!r.ok) throw new Error(`HTTP ${r.status}`);
      return r.blob();
    })
    .then((b) => {
      seg.src = URL.createObjectURL(b);
    })
    .catch(() => {
      seg.src = v.url; // play it from the server instead
    })
    .finally(() => {
      if (v.seq === 0) mark(turn.marks, 'clipReady');
      seg.ready = true;
      if (turn.muted) segmentDone({ seg });
      else pump(turn);
    });
}

// pump plays the turn's next clip if it is ready and the screen is free.
function pump(turn) {
  if (!turn || turn !== audioTurn || turn.muted || turn.holding || micBusy()) return false;
  // Only a history clip started before this turn's 202 can play while the
  // turn has the audio (a later one mutes it); the reply replaces it (C3).
  if (playing && playing.kind !== 'history') return false;
  const seg = turn.segs.get(turn.nextSeq);
  if (!seg || !seg.ready) return false;
  turn.nextSeq++;
  turn.played++;
  playAudio(seg.src || seg.url, { kind: 'reply', turn, seg });
  return true;
}

function segmentDone(what) {
  const seg = what && what.seg;
  if (seg && seg.src.startsWith('blob:')) URL.revokeObjectURL(seg.src);
  if (seg) seg.src = '';
}

function mute(turn) {
  turn.muted = true;
  if (turn.segs) for (const seg of turn.segs.values()) segmentDone({ seg });
}

// muteReplies stops a stream turn's later clips; its text keeps updating.
function muteReplies() {
  if (audioTurn) mute(audioTurn);
  audioTurn = null;
}

// hold (P16): back in front, the events missed while away come in a burst
// once the stream is open again, and the server ends it with voice.caughtUp
// (code review C2). No clip plays until then, so a turn that finished
// meanwhile plays nothing (its RUN_FINISHED comes in the burst) and one
// still running plays the missed clips not yet played, then goes on live.
// If voice.caughtUp never comes, the hold ends REPLAY_SAFETY_MS after the
// stream opens, with the same rule: a slow reconnect must not end it early.
function hold(turn) {
  turn.holding = true;
  clearTimeout(turn.holdTimer);
}

function holdSafety(turn) {
  if (!turn.holding) return;
  clearTimeout(turn.holdTimer);
  turn.holdTimer = setTimeout(() => endHold(turn), REPLAY_SAFETY_MS);
}

function endHold(turn) {
  clearTimeout(turn.holdTimer);
  turn.holding = false;
  turn.away = false; // live again: a later catch-up may play as usual
  if (!turn.finished) pump(turn);
}

// resumeStream always opens a new stream after the last event seen (code
// review C1): iOS can hand back a socket that is gone but still reads as
// OPEN, and page code cannot see the server's pings. Ids drop repeats.
function resumeStream(turn) {
  if (turn.finished) return;
  hold(turn);
  closeStream(turn);
  openStream(turn, turn.lastEventId);
}

// streamFinished ends a stream turn on its RUN_FINISHED, from the stream
// or, fromHistory, found by the clientId catch-up.
function streamFinished(turn, ev, fromHistory = false) {
  closeStream(turn);
  turn.finished = true;
  // Finished while the app was away (P16): show the reply, play nothing.
  if (turn.holding || (fromHistory && turn.away)) mute(turn);
  clearTimeout(turn.holdTimer);
  turn.holding = false;
  addLocalRow(turn.repo, ev);
  if (!finishTurn(turn)) {
    mute(turn);
    return;
  }
  const r = ev.result || {};
  if (fromHistory && turn.played === 0 && !turn.muted && r.audio) {
    // Nothing of it played yet: the joined file has every clip.
    mute(turn);
    showAnswer(turn, r);
    return;
  }
  showTranscript(r.transcript ?? turn.transcript, turn.repo);
  showReply(r.reply ?? turn.msgText, r.note, !r.audio, micWarning(turn, r));
  if (playing && playing.turn === turn) return; // speaking goes on
  if (!pump(turn)) setState('idle');
}

function streamFailed(turn, ev) {
  closeStream(turn);
  turn.finished = true;
  addLocalRow(turn.repo, ev);
  if (audioTurn === turn) {
    muteReplies();
    if (playing && playing.turn === turn) stopAudio();
  } else {
    mute(turn);
  }
  if (!finishTurn(turn, 'error')) return;
  const md = ev.metadata || {};
  showFailure(turn, md.transcript ?? turn.transcript, new ApiError(ev.message || 'failed', { stage: ev.code || '' }));
}

// ---------- playback (Task 5) ----------


// A reply plays in the speaking state. A history clip changes the state only
// when nothing else is going on, so a turn's "Thinking…" and wake lock stay
// while it plays (review C4).
function playAudio(url, what) {
  if (playing && playing !== what) segmentDone(playing);
  playing = what;
  const a = el.player;
  a.src = url;
  if (what.kind === 'reply' || state === 'idle' || state === 'error' || state === 'speaking') setState('speaking');
  else syncStop();
  const p = a.play();
  // A newer playAudio aborts this play(); its rejection is not the new clip's.
  if (p && p.catch) p.catch(() => {
    if (playing === what) audioFailed();
  });
}

function audioFailed() {
  if (!playing) return;
  const what = playing;
  playing = null;
  syncStop();
  segmentDone(what);
  if (what.kind === 'history') {
    if (what.label) what.label.textContent = 'Audio expired';
  } else if (!el.note.textContent.includes('(audio failed)')) {
    el.note.textContent = [el.note.textContent, '(audio failed)'].filter(Boolean).join(' ');
    el.note.hidden = false;
  }
  if (pump(what.turn) || pump(audioTurn)) return; // go on with the next clip
  clipEnded();
}

// clipEnded leaves the speaking state; any other state belongs to a turn.
// A stream turn still running goes back to thinking until its next clip.
function clipEnded() {
  if (state !== 'speaking') return;
  if (pending && !pending.done && pending.runId) setState('thinking', { status: `Still working in ${pending.repo}…` });
  else if (pending && !pending.done) setState('thinking');
  else setState('idle');
}

// stopAudio is the Stop button and every press: it also mutes the rest of
// a stream turn's clips.
function stopAudio() {
  muteReplies();
  if (!playing) return;
  const what = playing;
  playing = null;
  el.player.pause();
  segmentDone(what);
  syncStop();
  clipEnded();
}

el.player.addEventListener('ended', () => {
  if (!playing) return;
  const what = playing;
  playing = null;
  syncStop();
  segmentDone(what);
  // The player is free: the next clip of this turn, or of the turn that
  // waited behind another clip (a history Play before its first clip).
  if (pump(what.turn) || pump(audioTurn)) return;
  clipEnded();
});
// The first sound of a turn: its plain reply, or its stream turn's seq 0.
el.player.addEventListener('playing', () => {
  const what = playing;
  if (!what || what.kind !== 'reply') return;
  const marks = what.marks || what.turn?.marks;
  if (!marks || marks.firstPlay !== undefined || (what.seg && what.seg.seq !== 0)) return;
  mark(marks, 'firstPlay');
  reportTiming(marks, marks === shownMarks && !micBusy());
});
el.player.addEventListener('error', () => {
  if (playing) audioFailed();
});
el.stop.addEventListener('click', stopAudio);

// ---------- leaving and coming back ----------

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') {
    if (pending && !pending.done && pending.runId) pending.away = true;
    pressing = false; // a mic still opening is closed when it arrives
    spaceHeld = false; // its keyup goes to another app
    if (recorder && recorder.state === 'recording') {
      discardRecording = true;
      pressing = false;
      stopRecording();
    }
    return;
  }
  // Back in front: iOS dropped the wake lock, and a long turn may have
  // lost its request while the app was suspended.
  syncWakeLock();
  // A stream turn's connection was likely dropped: pick it up after the
  // last event seen (P16).
  if (pending && !pending.done && pending.runId) resumeStream(pending);
  else if (pending && !pending.done && pending.uploaded) startCatchUp(pending);
  if (repos.length === 0 && state === 'error') start();
});

start();
