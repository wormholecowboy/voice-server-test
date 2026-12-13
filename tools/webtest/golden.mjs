// The real server's responses, recorded by internal/integration's TestGolden
// into golden/ (refresh: go test -tags integration -count=1
// ./internal/integration/ -run TestGolden -update).
import { readFileSync } from 'node:fs';

const dir = new URL('./golden/', import.meta.url);
const read = (name) => readFileSync(new URL(name, dir), 'utf8');

export const manifest = JSON.parse(read('manifest.json'));

// recorded returns a recorded response by its file: {method, path, status, contentType, text}.
export function recorded(file) {
  const e = manifest.find((m) => m.file === file);
  if (!e) throw new Error(`golden: ${file} is not in manifest.json`);
  return { ...e, text: read(file) };
}

// parseSSE splits an event stream into its frames, as a browser reads them:
// {id, data}, id null for a frame with no id line. Comments and retry are skipped.
export function parseSSE(text) {
  const frames = [];
  let id = null;
  let data = [];
  for (const line of text.split('\n')) {
    if (line === '') {
      if (data.length > 0) frames.push({ id, data: data.join('\n') });
      id = null;
      data = [];
    } else if (line.startsWith('id: ')) id = Number(line.slice(4));
    else if (line.startsWith('data: ')) data.push(line.slice(6));
    else if (!line.startsWith(':') && !line.startsWith('retry: ')) throw new Error(`golden: unexpected SSE line ${line}`);
  }
  return frames;
}
