#!/usr/bin/env python3
"""Persistent Piper TTS worker.

Loads one voice model once, then renders newline-delimited JSON requests
read from stdin until stdin closes (or the process is terminated).
Internal implementation detail of MuPiBox-NG's warm-worker TTS engine
(see piper_warm.go's WarmPiperEngine) -- not a standalone tool, and not a
public interface. Embedded into the mupibox binary at build time
(//go:embed piper_worker.py) and written to a temp file at engine
startup, so a normal install never needs to ship/track this file
separately from the binary that talks to it.

Protocol, one JSON object per line each direction:
  stdin:  {"text": "...", "output_path": "...", "speaker_id": 3}
          ("speaker_id" omitted or null for single-speaker voices)
  stdout: {"ok": true} or {"ok": false, "error": "..."}
A single {"ready": true} line is written once, after the model finishes
loading, before the first request line is read -- the Go side waits for
this before sending any request.

A per-request exception is caught and reported as {"ok": false, ...}
without exiting the loop: one bad request must not take down the whole
warm worker (and so force every other render on the same generation to
pay a fresh cold-start reconnect).
"""
import argparse
import json
import sys
import wave

from piper import PiperVoice
from piper.config import SynthesisConfig


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--model", required=True)
    parser.add_argument("--config", default=None)
    args = parser.parse_args()

    try:
        voice = PiperVoice.load(args.model, args.config)
    except Exception as exc:  # model failed to load: report once, exit
        sys.stdout.write(json.dumps({"ready": False, "error": str(exc)}) + "\n")
        sys.stdout.flush()
        return 1

    sys.stdout.write(json.dumps({"ready": True}) + "\n")
    sys.stdout.flush()

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
            text = req["text"]
            output_path = req["output_path"]
            speaker_id = req.get("speaker_id")
            syn_config = SynthesisConfig(speaker_id=speaker_id) if speaker_id is not None else None
            with wave.open(output_path, "wb") as wav_file:
                voice.synthesize_wav(text, wav_file, syn_config=syn_config)
            sys.stdout.write(json.dumps({"ok": True}) + "\n")
        except Exception as exc:
            sys.stdout.write(json.dumps({"ok": False, "error": str(exc)}) + "\n")
        sys.stdout.flush()

    return 0


if __name__ == "__main__":
    sys.exit(main())
