#!/bin/sh
# Runs on the Sprite: speaks each question with Deepgram, sends it through the
# running server as a judge would, and prints the first chunk and the timings.
# Usage: PASSWORD=... DEEPGRAM_BASE=... ./bench.sh [question ...]
set -e
URL=${URL:-http://localhost:8080}
curl -s -c /tmp/bench.jar -o /dev/null -d name=${NAME:-judge} --data-urlencode password="$PASSWORD" "$URL/login"
[ $# -gt 0 ] || set -- 'What is the tallest mountain in Europe?' 'How far away is the moon?' \
  'Give me a quick tip for sleeping better.' 'Why is the sky blue?' 'What should I cook for dinner tonight?'
for q in "$@"; do
  curl -s -o /tmp/bench.wav -X POST "$DEEPGRAM_BASE/v1/speak?model=aura-2-thalia-en&encoding=linear16&container=wav" \
    -H 'Content-Type: application/json' -d "{\"text\":\"$q\"}"
  curl -s -b /tmp/bench.jar -X POST -H 'Content-Type: audio/wav' --data-binary @/tmp/bench.wav "$URL/api/turn" |
    python3 -c '
import sys, json
first = None
for line in sys.stdin:
    e = json.loads(line)
    if e["type"] == "sentence" and first is None:
        first = e["text"]
    if e["type"] == "done":
        t = e["timings"]
        print("%6s ms first audio | text %s | stt %s | %s" % (t.get("first_audio", "-"), t.get("llm_first_text", "-"), t["stt"], first))
'
done
