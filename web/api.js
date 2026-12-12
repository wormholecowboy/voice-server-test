// Calls to the voice server. Every failure is an ApiError with the HTTP
// status, the pipeline stage the server named ("network" when there was no
// usable answer), and the run id and transcript when the turn got that far.

export class ApiError extends Error {
  constructor(message, { status = 0, stage = '', runId = '', transcript = '' } = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.stage = stage;
    this.runId = runId;
    this.transcript = transcript;
  }
}

const SHORT_TIMEOUT_MS = 20000;

// fromBody turns a response's status and text into a value or an ApiError.
// A body that is not JSON (a Tailscale or proxy error page) counts as a
// network problem.
function fromBody(status, statusText, text) {
  let body = null;
  if (text !== '') {
    try {
      body = JSON.parse(text);
    } catch {
      throw new ApiError(statusText || `HTTP ${status}`, { status, stage: 'network' });
    }
  }
  if (status >= 200 && status < 300) return body;
  if (body === null || typeof body !== 'object') {
    throw new ApiError(statusText || `HTTP ${status}`, { status, stage: 'network' });
  }
  throw new ApiError(body.error || statusText || `HTTP ${status}`, {
    status,
    stage: body.stage ?? '',
    runId: body.runId ?? '',
    transcript: body.transcript ?? '',
  });
}

async function call(path, { method = 'GET', timeoutMs = SHORT_TIMEOUT_MS } = {}) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  let res;
  try {
    res = await fetch(path, { method, signal: ctrl.signal, cache: 'no-store' });
  } catch (err) {
    throw new ApiError(ctrl.signal.aborted ? 'timed out' : (err.message || 'network error'), { stage: 'network' });
  } finally {
    clearTimeout(timer);
  }
  let text;
  try {
    text = await res.text();
  } catch (err) {
    throw new ApiError(err.message || 'network error', { status: res.status, stage: 'network' });
  }
  return fromBody(res.status, res.statusText, text);
}

export function getInfo() {
  return call('/api/info');
}

export function getRepos() {
  return call('/api/repos');
}

export function getHistory(repo, n = 50) {
  return call(`/api/history?repo=${encodeURIComponent(repo)}&n=${n}`);
}

export function newSession(repo) {
  return call(`/api/repos/${encodeURIComponent(repo)}/new-session`, { method: 'POST' });
}

// sendTurn uploads one recording. It uses XMLHttpRequest, not fetch,
// because only XHR says when the upload has finished: onUploaded fires
// then, and the turn runs to the end on the server even if this request
// is lost afterwards. clientId is written into the turn's history line,
// so a lost request can find its own answer there (review C2). With
// stream, the server answers 202 {runId} at once and the turn's events
// come from openEvents.
export function sendTurn(repo, blob, mimeType, { onUploaded = () => {}, timeoutMs, clientId, stream = false } = {}) {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    form.append('repo', repo);
    if (clientId) form.append('clientId', clientId);
    form.append('audio', blob, (mimeType || blob.type).includes('mp4') ? 'turn.m4a' : 'turn.webm');

    const xhr = new XMLHttpRequest();
    xhr.open('POST', stream ? '/api/turn?stream=1' : '/api/turn');
    xhr.timeout = timeoutMs;
    xhr.upload.onload = () => onUploaded();
    xhr.onload = () => {
      try {
        resolve(fromBody(xhr.status, xhr.statusText, xhr.responseText));
      } catch (err) {
        reject(err);
      }
    };
    xhr.ontimeout = () => reject(new ApiError('timed out', { stage: 'network' }));
    xhr.onerror = () => reject(new ApiError('network error', { stage: 'network' }));
    xhr.onabort = () => reject(new ApiError('cancelled', { stage: 'network' }));
    xhr.send(form);
  });
}

// openEvents opens a stream turn's events, after the event id given (-1
// for all of them). The browser reconnects by itself with Last-Event-ID.
export function openEvents(runId, after = -1) {
  const q = after >= 0 ? `?after=${after}` : '';
  return new window.EventSource(`/api/turns/${encodeURIComponent(runId)}/events${q}`);
}
