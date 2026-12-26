"""Kokoro TTS sidecar.

Loads Kokoro once, then makes wav files on request. Talks JSON lines:
  stdout, once:  {"ready": true}
  stdin:         {"id": "1", "text": "...", "voice": "af_heart", "speed": 1.0, "out": "/abs/path.wav"}
  stdout:        {"id": "1", "ok": true, "seconds": 2.4}
             or  {"id": "1", "ok": false, "error": "..."}
All logging goes to stderr, so stdout carries only protocol lines.

Run by the Go server as:
  uv run --project tts python tts/kokoro_server.py --model M --voices V
"""

import argparse
import json
import sys
import time


def log(msg: str) -> None:
    print(f"kokoro_server: {msg}", file=sys.stderr, flush=True)


def send(obj: dict) -> None:
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--model", required=True, help="path to kokoro-v1.0.onnx")
    parser.add_argument("--voices", required=True, help="path to voices-v1.0.bin")
    args = parser.parse_args()

    # Imported here so --help works without the dependencies installed.
    import soundfile
    from kokoro_onnx import Kokoro

    start = time.monotonic()
    kokoro = Kokoro(args.model, args.voices)
    log(f"model loaded in {time.monotonic() - start:.1f}s")
    send({"ready": True})

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        req_id = None
        try:
            req = json.loads(line)
            req_id = req.get("id")
            text = req["text"]
            out = req["out"]
            voice = req.get("voice") or "af_heart"
            speed = float(req.get("speed") or 1.0)
            t0 = time.monotonic()
            # Kokoro voice names start with a language letter: b = British English.
            lang = "en-gb" if voice.startswith("b") else "en-us"
            samples, sample_rate = kokoro.create(text, voice=voice, speed=speed, lang=lang)
            soundfile.write(out, samples, sample_rate)
            seconds = len(samples) / sample_rate
            log(f"id={req_id} {len(text)} chars -> {seconds:.1f}s audio in {time.monotonic() - t0:.2f}s")
            send({"id": req_id, "ok": True, "seconds": seconds})
        except Exception as e:  # keep serving after a bad request
            log(f"id={req_id} failed: {e!r}")
            send({"id": req_id, "ok": False, "error": str(e) or type(e).__name__})
    return 0


if __name__ == "__main__":
    sys.exit(main())
