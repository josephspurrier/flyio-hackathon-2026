# Runs on the Sprite with ANTHROPIC_BASE=<gateway url>; needs ~/voice/prompt.txt
# (the system prompt from brain.go). See the comment at its use in brain.go.
import json, os, statistics, time, urllib.request
A = os.environ["ANTHROPIC_BASE"]
SYS = open(os.path.expanduser("~/voice/prompt.txt")).read() + "\n- You can search the web. Use it for anything current or that you are unsure of. Before searching, say a few words such as \"Let me check.\""
Q = ["What's the weather in Denver right now?", "Who won the most recent Super Bowl?", "What is the latest version of Go?",
     "What's the top news story today?", "When is the next SpaceX launch?", "What is Apple's stock price right now?",
     "Who is the current prime minister of the United Kingdom?", "What movies are out in theaters this weekend?",
     "What is Fly.io Sprites?", "What is the tallest mountain in Europe?"]
def run(q, tool):
    body = {"model": "claude-sonnet-5-5", "max_tokens": 1024, "stream": True, "system": SYS,
            "output_config": {"effort": "low"}, "tools": [{"type": tool, "name": "web_search", "max_uses": 1}],
            "messages": [{"role": "user", "content": q}]}
    r = urllib.request.Request(A + "/v1/messages", data=json.dumps(body).encode(),
        headers={"content-type": "application/json", "anthropic-version": "2023-06-01"}, method="POST")
    t = time.time(); first = None; after = None; text = ""; searched = False; inp = 0
    for line in urllib.request.urlopen(r, timeout=90):
        line = line.decode().strip()
        if not line.startswith("data: "): continue
        e = json.loads(line[6:])
        if e["type"] == "message_start": inp = e["message"]["usage"]["input_tokens"]
        if e["type"] == "content_block_start" and e["content_block"]["type"] == "web_search_tool_result": searched = True
        if e["type"] == "content_block_delta" and e["delta"]["type"] == "text_delta":
            now = (time.time() - t) * 1000
            if first is None: first = now
            if searched and after is None: after = now
            text += e["delta"]["text"]
        if e["type"] == "message_delta": u = e["usage"]
    return first, after, (time.time() - t) * 1000, searched, u.get("input_tokens", inp), text
for tool in ["web_search_20250305", "web_search_20260209"]:
    ans = []
    for q in Q:
        try: f, a, tot, s, inp, tx = run(q, tool)
        except Exception as ex: print(tool, "FAIL", q, ex); continue
        ans.append(a or f)
        print("%s first %5.0f answer %5s total %5.0f in %6s | %s" % (tool[-8:], f or -1, "%.0f" % a if a else "-", tot, inp, tx.replace("\n", " ")[:170]))
    v = sorted(ans); print("%s p50 answer-text %.0f max %.0f" % (tool, statistics.median(v), v[-1]))
