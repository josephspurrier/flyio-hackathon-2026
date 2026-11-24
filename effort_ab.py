# Runs on the Sprite with ANTHROPIC_BASE=<gateway url>; needs ~/voice/prompt.txt
# (the system prompt from brain.go). See the comment at its use in brain.go.
import json, os, statistics, time, urllib.request
A = os.environ["ANTHROPIC_BASE"]
SYS = open(os.path.expanduser("~/voice/prompt.txt")).read()
Q = ["What is the tallest mountain in Europe?", "How far away is the moon?", "Why is the sky blue?",
     "What should I cook for dinner tonight?", "If I leave at 3:40 and the drive is 2 hours 35 minutes, when do I arrive?",
     "Is a tomato a fruit or a vegetable?", "How many weeks are in three and a half years, roughly?",
     "Explain what a black hole is.", "Should I learn Go or Rust first?", "What's a good name for a golden retriever?"]
def run(q, effort):
    body = {"model": "claude-sonnet-5-5", "max_tokens": 1024, "stream": True, "system": SYS,
            "output_config": {"effort": effort}, "messages": [{"role": "user", "content": q}]}
    r = urllib.request.Request(A + "/v1/messages", data=json.dumps(body).encode(),
        headers={"content-type": "application/json", "anthropic-version": "2023-06-01"}, method="POST")
    t = time.time(); first = None; text = ""; think = False; out = 0
    for line in urllib.request.urlopen(r, timeout=60):
        line = line.decode().strip()
        if not line.startswith("data: "): continue
        e = json.loads(line[6:])
        if e["type"] == "content_block_start" and e["content_block"]["type"] == "thinking": think = True
        if e["type"] == "content_block_delta" and e["delta"]["type"] == "text_delta":
            if first is None: first = (time.time() - t) * 1000
            text += e["delta"]["text"]
        if e["type"] == "message_delta": out = e["usage"]["output_tokens"]
    return first, (time.time() - t) * 1000, think, out, text
res = {"low": [], "medium": []}
for rnd in range(2):
    for i, q in enumerate(Q):
        for eff in (["low", "medium"] if (i + rnd) % 2 == 0 else ["medium", "low"]):
            f, tot, th, out, tx = run(q, eff)
            res[eff].append(f)
            if rnd == 0: print("%-6s first %5.0f total %5.0f think=%s out=%3d | %s" % (eff, f, tot, th, out, tx.replace("\n", " ")[:150]))
for k, v in res.items():
    v = sorted(v); print("%s n=%d first-text p50 %.0f p90 %.0f" % (k, len(v), statistics.median(v), v[int(len(v) * .9)]))
