// Voice to Repos: hold to talk, release to send, hear the reply.
// Every UI change goes through setState. Nothing from the server or Claude
// is ever parsed as HTML: rows are built with createElement and textContent.

import { ApiError, getHistory, getInfo, getRepos, newSession, sendTurn } from './api.js?v=2';

const STATES = ['idle', 'recording', 'sending', 'thinking', 'speaking', 'error'];
const TYPES = ['audio/mp4', 'audio/webm;codecs=opus', 'audio/webm'];
const MIN_RECORDING_MS = 400;
const MAX_RECORDING_MS = 120000;
const FALLBACK_TURN_TIMEOUT_MS = 950000; // the server's WriteTimeout at the default settings
const CLIENT_MARGIN_MS = 30000;
const CATCH_UP_EVERY_MS = 5000;
const HISTORY_N = 50;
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
// {repo, clientId, pressedAt, uploaded, done, lost, prev}.
let pending = null;
let playing = null; // the clip playing: {kind: 'reply'|'history', label?}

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
    idle: detail.status ?? (repo ? 'Hold to talk' : ''),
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

// Stop follows the clip, not the state: a history clip can play while a
// turn is still thinking (review C4).
function syncStop() {
  el.stop.hidden = !playing;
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
  loadHistory();
}

el.repo.addEventListener('change', () => {
  localStorage.setItem('repo', currentRepo());
  clearTurnView();
  if (state === 'idle' || state === 'error') setState('idle');
  loadHistory();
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

function showReply(text, note, audioMissing) {
  renderReply(el.reply, text || '');
  el.reply.hidden = !text;
  const notes = [];
  if (audioMissing) notes.push('(no audio)');
  if (note && note.includes('not saved to history')) notes.push('Not saved to history, so the next message starts a new conversation.');
  el.note.textContent = notes.join(' ');
  el.note.hidden = notes.length === 0;
}

function errorText(err) {
  if (!(err instanceof ApiError)) return String(err && err.message ? err.message : err);
  if (err.status === 403) return 'This Tailscale login is not allowed';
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

// micBusy is true from a press until its recording has been handed off.
// An answer that lands then goes to history only, so it never plays over
// the new recording or changes its state (review C3).
function micBusy() {
  return pressing || recorder !== null || state === 'recording';
}

// settle ends a press that sent nothing. If an earlier turn is still being
// waited on, the screen goes back to it rather than to idle (review C3).
function settle(next, status) {
  if (pending && !pending.done) {
    const wait = `Thinking in ${pending.repo}…`;
    setState('thinking', { status: status ? `${status}. ${wait}` : wait });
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

el.talk.addEventListener('pointerdown', async (e) => {
  if (e.button !== 0 || pressing || recorder) return;
  const repo = currentRepo();
  if (!repo) return;
  const mimeType = pickType();
  if (mimeType === null || !navigator.mediaDevices?.getUserMedia) {
    settle('error', 'This browser cannot record audio');
    return;
  }
  pressing = true;
  const press = ++pressSeq;
  try {
    el.talk.setPointerCapture(e.pointerId);
  } catch {
    // capture is a nicety; recording still works without it
  }
  // A turn still being waited on is kept: it is replaced only when this
  // press actually sends a recording (review C3).
  stopAudio();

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
  if (press !== pressSeq) {
    // Released and pressed again before this press's mic opened.
    closeMic(stream);
    return;
  }
  if (!pressing) {
    // Released (or the permission prompt took the touch) before the mic opened.
    closeMic(stream);
    settle('idle');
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
  recorder.addEventListener('stop', () => onRecorderStop(repo));
  recorder.start();
  recStartedAt = performance.now();
  clearInterval(recTimer);
  recTimer = setInterval(() => {
    const ms = performance.now() - recStartedAt;
    if (state === 'recording') setStatus(`Recording… ${Math.floor(ms / 1000)} s`);
    if (ms >= MAX_RECORDING_MS) stopRecording();
  }, 250);
  clearTurnView();
  setState('recording');
});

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

function release() {
  pressing = false;
  stopRecording();
}

el.talk.addEventListener('pointerup', () => {
  unlockAudio();
  release();
});
el.talk.addEventListener('pointercancel', release);
el.talk.addEventListener('lostpointercapture', release);

function stopRecording() {
  clearInterval(recTimer);
  if (recorder && recorder.state === 'recording') recorder.stop(); // only once
}

function onRecorderStop(repo) {
  const type = recorder.mimeType || 'audio/mp4';
  const blob = new Blob(chunks, { type });
  const ms = performance.now() - recStartedAt;
  recorder = null;
  chunks = [];
  closeMic(micStream); // before any reply plays (iOS earpiece bug)
  micStream = null;
  if (discardRecording) {
    settle('idle', 'Recording stops if the app is closed');
    return;
  }
  if (ms < MIN_RECORDING_MS || blob.size === 0) {
    settle('idle', pending && !pending.done ? 'Too short to send' : 'Hold to talk (hold the button while you speak)');
    return;
  }
  sendRecording(repo, blob, type);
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

function sendRecording(repo, blob, type) {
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
  };
  if (prev) stopCatchUp();
  pending = turn;
  setState('sending');
  sendTurn(repo, blob, type, {
    clientId: turn.clientId,
    timeoutMs: turnTimeoutMs + CLIENT_MARGIN_MS,
    onUploaded: () => {
      turn.uploaded = true;
      if (pending === turn && state === 'sending') setState('thinking');
    },
  }).then(
    (resp) => turnAnswered(turn, resp),
    (err) => turnFailed(turn, err),
  );
}

// finishTurn marks a turn done. It returns true when the turn owns the
// screen and may show its answer: it is the one being waited on and no
// press is recording over it.
function finishTurn(turn) {
  turn.done = true;
  turn.prev = null;
  if (pending !== turn) return false; // a newer send took over the screen
  pending = null;
  stopCatchUp();
  if (micBusy()) return false; // the answer is in history; the press goes on
  return true;
}

function showAnswer(turn, r) {
  showTranscript(r.transcript, turn.repo);
  showReply(r.reply, r.note, !r.audio);
  if (r.audio) playAudio(`/audio/${encodeURIComponent(r.audio)}`, { kind: 'reply' });
  else setState('idle');
}

function showFailure(turn, transcript, err) {
  if (transcript || turn.repo !== currentRepo()) showTranscript(transcript, turn.repo);
  setState('error', { status: errorText(err) });
}

function turnAnswered(turn, resp) {
  if (turn.done) return;
  const name = resp.audioUrl ? resp.audioUrl.replace(/^\/audio\//, '') : '';
  const result = { transcript: resp.transcript, reply: resp.reply, audio: name, note: resp.note, clientId: turn.clientId };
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
    if (!finishTurn(turn)) return;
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
    if (!micBusy()) setState('thinking', { status: errorText(err) });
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
  if (!finishTurn(turn)) return;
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
  if (!micBusy()) setState('thinking', { status: `Waiting for the answer in ${turn.repo}…` });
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
    if (!finishTurn(turn)) return;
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
  addLocalRow(turn.repo, ev);
  if (!finishTurn(turn)) return;
  if (ev.type === 'RUN_FINISHED') {
    showAnswer(turn, ev.result || {});
  } else {
    const md = ev.metadata || {};
    showFailure(turn, md.transcript, new ApiError(ev.message || 'failed', { stage: ev.code || '' }));
  }
}

// ---------- playback (Task 5) ----------


// A reply plays in the speaking state. A history clip changes the state only
// when nothing else is going on, so a turn's "Thinking…" and wake lock stay
// while it plays (review C4).
function playAudio(url, what) {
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
  if (what.kind === 'history') {
    if (what.label) what.label.textContent = 'Audio expired';
  } else {
    el.note.textContent = [el.note.textContent, '(audio failed)'].filter(Boolean).join(' ');
    el.note.hidden = false;
  }
  clipEnded();
}

// clipEnded leaves the speaking state; any other state belongs to a turn.
function clipEnded() {
  if (state === 'speaking') setState('idle');
}

function stopAudio() {
  if (!playing) return;
  playing = null;
  el.player.pause();
  syncStop();
  clipEnded();
}

el.player.addEventListener('ended', () => {
  if (!playing) return;
  playing = null;
  syncStop();
  clipEnded();
});
el.player.addEventListener('error', () => {
  if (playing) audioFailed();
});
el.stop.addEventListener('click', stopAudio);

// ---------- leaving and coming back ----------

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') {
    pressing = false; // a mic still opening is closed when it arrives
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
  if (pending && !pending.done && pending.uploaded) startCatchUp(pending);
  if (repos.length === 0 && state === 'error') start();
});

start();
