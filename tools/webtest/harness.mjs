// Fake page for app.js: just enough DOM, media and network to drive flows.
import assert from 'node:assert/strict';

let now = 1000;
globalThis.performance = { now: () => now };
const advance = (ms) => { now += ms; };

class El {
  constructor(id = '') { this.id = id; this.textContent = ''; this.hidden = false; this.value = ''; this.disabled = false;
    this.dataset = {}; this.children = []; this.handlers = {}; this.className = ''; this.src = ''; this.scrollTop = 0; this.scrollHeight = 0;
    this.classList = { toggle() {} }; this.label = null; }
  append(...c) { this.children.push(...c); }
  replaceChildren(...c) { this.children = c; }
  addEventListener(t, f) { (this.handlers[t] ||= []).push(f); }
  fire(t, ev = {}) { for (const f of this.handlers[t] || []) f({ preventDefault() {}, stopPropagation() {}, button: 0, pointerId: 1, ...ev }); }
  querySelector(sel) { if (sel === '.talk-label') return (this.label ||= new El()); return null; }
  setPointerCapture() {}
  blur() { this.blurred = (this.blurred || 0) + 1; }
  // A real element fires playing once sound starts (the silent unlock too),
  // timing.playingDelay ms later, and drops it if the src changed meanwhile.
  play() {
    this.playing = true;
    if (this.id === 'player' && !this.src.startsWith('data:')) plays.push(this.src);
    const src = this.src;
    queueMicrotask(() => {
      if (this.src !== src) return;
      advance(timing.playingDelay);
      this.fire('playing');
    });
    return Promise.resolve();
  }
  pause() { this.playing = false; }
}
export const plays = []; // what the player played, the silent unlock left out
const els = {};
const body = new El('body');
const main = new El('main');
globalThis.document = {
  body, visibilityState: 'visible', handlers: {},
  getElementById: (id) => (els[id] ||= new El(id)),
  querySelector: (s) => (s === 'main' ? main : null),
  createElement: () => new El(),
  addEventListener(t, f) { (this.handlers[t] ||= []).push(f); },
  // fire hands a key event to the app; ev.prevented tells if it called preventDefault.
  fire(t, ev = {}) { for (const f of this.handlers[t] || []) f(Object.assign(ev, { preventDefault() { ev.prevented = true; } })); },
};
globalThis.window = globalThis;
const winHandlers = {};
globalThis.addEventListener = (t, f) => { (winHandlers[t] ||= []).push(f); };
export const fireWindow = (t) => { for (const f of winHandlers[t] || []) f({}); };
// The app's timing and wake-lock notes, kept for the flows to read.
export const infos = [];
console.info = (...a) => { infos.push(a); };
globalThis.confirm = () => true;
const store = {};
globalThis.localStorage = { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = v; }, removeItem: (k) => { delete store[k]; } };
export { store };
globalThis.location = { search: '' };
globalThis.requestAnimationFrame = (f) => setTimeout(f, 0);

// Fake EventSource: tests push events with ids, or fail it as the browser would.
// An event pushed with no id gets the last id seen on this EventSource, as a
// browser's last event ID buffer gives it (voice.caughtUp has no id line).
export const sources = [];
globalThis.EventSource = class {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  constructor(url) { this.url = url; this.readyState = 0; this.onmessage = null; this.onerror = null; this.onopen = null; this.lastId = ''; sources.push(this); }
  close() { this.readyState = 2; }
  // open is what a browser does when it connects (or reconnects); the first push opens it too.
  open() { if (this.readyState === 2) throw new Error('open of a closed EventSource'); this.readyState = 1; this.onopen?.({}); }
  push(ev, id) { this.pushRaw(JSON.stringify(ev), id); }
  // pushRaw hands over a data line as the server sent it (golden replays).
  pushRaw(data, id) {
    if (this.readyState === 2) throw new Error('push to a closed EventSource');
    if (this.readyState === 0) this.open();
    if (id !== undefined && id !== null) this.lastId = String(id);
    this.onmessage?.({ data, lastEventId: this.lastId });
  }
  // caughtUp is the server's voice.caughtUp after the backlog (no id).
  caughtUp(lastId = -1) { this.push({ type: 'CUSTOM', timestamp: Date.now(), name: 'voice.caughtUp', value: { lastId } }); }
  fail(st) { this.readyState = st === 'CLOSED' ? 2 : 0; this.onerror?.({}); }
};
export const revoked = [];
URL.createObjectURL = (b) => `blob:${b.path}`;
URL.revokeObjectURL = (u) => { revoked.push(u); };
// media.hold keeps each getUserMedia call open until a flow calls
// media.open(); media.fail makes the calls throw it; media.label names the
// fake mic; media.asks counts the calls.
// media.tracks keeps every track handed out; each one's stopped is set when
// the app closes it (the mic light goes off).
export const media = { hold: false, fail: null, label: 'Fake Mic', asks: 0, waiting: [], tracks: [],
  open() { for (const r of this.waiting.splice(0)) r(); },
  allStopped() { return this.tracks.every((t) => t.stopped); } };
const fakeStream = () => {
  const track = { label: media.label, muted: false, stopped: false, stop() { this.stopped = true; },
    getSettings: () => ({ sampleRate: 48000, channelCount: 1 }) };
  media.tracks.push(track);
  return { getTracks: () => [track], getAudioTracks: () => [track] };
};
Object.defineProperty(globalThis, "navigator", { value: { mediaDevices: { getUserMedia: async () => {
  media.asks++;
  if (media.fail) throw media.fail;
  // The stream is made when the mic opens, so its label is the one set then.
  if (media.hold) await new Promise((r) => media.waiting.push(r));
  return fakeStream();
} } }, configurable: true });
globalThis.MediaRecorder = class {
  static isTypeSupported(t) { return t === 'audio/mp4'; }
  constructor() { this.state = 'inactive'; this.mimeType = 'audio/mp4'; this.h = {}; }
  addEventListener(t, f) { this.h[t] = f; }
  // A browser fires start a moment after start(): timing.startDelay ms.
  start() { this.state = 'recording'; queueMicrotask(() => { advance(timing.startDelay); this.h.start?.({}); }); }
  stop() { this.state = 'inactive'; this.h.dataavailable({ data: new Blob(['x'.repeat(100)]) }); this.h.stop(); }
};

// Fake time between a call and the event it leads to, so each timing mark
// gets its own time; 0 (the default) keeps the other flows as they were.
export const timing = { startDelay: 0, playingDelay: 0, fetchDelay: 0 };
export const xhrs = [];
globalThis.XMLHttpRequest = class {
  constructor() { this.upload = {}; xhrs.push(this); }
  open(m, u) { this.url = u; }
  send(form) { this.form = form; }
  respond(status, obj) { this.respondRaw(status, JSON.stringify(obj)); }
  respondRaw(status, text) { this.status = status; this.statusText = ''; this.responseText = text; this.onload(); }
};

// net.raw, when set, answers a path with a recorded {status, text} (golden
// replays); undefined falls through to the canned answers below.
export const net = { history: () => [], calls: [], raw: null };
globalThis.fetch = async (path, opts = {}) => {
  net.calls.push(path);
  const rec = net.raw && !path.startsWith('/audio/') ? net.raw(path) : undefined;
  if (rec) return { ok: rec.status < 300, status: rec.status, statusText: '', text: async () => rec.text };
  if (path.startsWith('/audio/')) {
    advance(timing.fetchDelay);
    if (net.audioFail) return { ok: false, status: 404, blob: async () => ({}) };
    return { ok: true, status: 200, blob: async () => ({ path }) };
  }
  let status = 200, body;
  if (path === '/api/info') body = { turnTimeoutMs: 950000 };
  else if (path === '/api/repos') body = [{ id: 'r1' }, { id: 'r2' }];
  else if (path.startsWith('/api/history')) body = await net.history(path);
  else if (path.includes('new-session')) { status = 204; body = undefined; }
  else status = 404;
  return { ok: status < 300, status, statusText: '', text: async () => (body === undefined ? '' : JSON.stringify(body)) };
};

export const tick = () => new Promise((r) => setTimeout(r, 0));
export const flush = async () => { for (let i = 0; i < 20; i++) await tick(); };
export const $ = (id) => els[id];
export const state = () => body.dataset.state;
export { advance, assert };

export async function record(ms = 1000) {
  $('talk').fire('pointerdown');
  await flush();
  advance(ms);
  $('talk').fire('pointerup');
  await flush();
}
