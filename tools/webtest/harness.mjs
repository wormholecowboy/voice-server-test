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
  play() { this.playing = true; return Promise.resolve(); }
  pause() { this.playing = false; }
}
const els = {};
const body = new El('body');
const main = new El('main');
globalThis.document = {
  body, visibilityState: 'visible', handlers: {},
  getElementById: (id) => (els[id] ||= new El(id)),
  querySelector: (s) => (s === 'main' ? main : null),
  createElement: () => new El(),
  addEventListener(t, f) { (this.handlers[t] ||= []).push(f); },
};
globalThis.window = globalThis;
globalThis.confirm = () => true;
const store = {};
globalThis.localStorage = { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = v; } };
Object.defineProperty(globalThis, "navigator", { value: { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) } }, configurable: true });
globalThis.MediaRecorder = class {
  static isTypeSupported(t) { return t === 'audio/mp4'; }
  constructor() { this.state = 'inactive'; this.mimeType = 'audio/mp4'; this.h = {}; }
  addEventListener(t, f) { this.h[t] = f; }
  start() { this.state = 'recording'; }
  stop() { this.state = 'inactive'; this.h.dataavailable({ data: new Blob(['x'.repeat(100)]) }); this.h.stop(); }
};

export const xhrs = [];
globalThis.XMLHttpRequest = class {
  constructor() { this.upload = {}; xhrs.push(this); }
  open(m, u) { this.url = u; }
  send(form) { this.form = form; }
  respond(status, obj) { this.status = status; this.statusText = ''; this.responseText = JSON.stringify(obj); this.onload(); }
};

export const net = { history: () => [], calls: [] };
globalThis.fetch = async (path, opts = {}) => {
  net.calls.push(path);
  let status = 200, body;
  if (path === '/api/info') body = { turnTimeoutMs: 950000 };
  else if (path === '/api/repos') body = [{ id: 'r1' }, { id: 'r2' }];
  else if (path.startsWith('/api/history')) body = await net.history(path);
  else if (path.includes('new-session')) { status = 204; body = undefined; }
  else status = 404;
  return { status, statusText: '', text: async () => (body === undefined ? '' : JSON.stringify(body)) };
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
