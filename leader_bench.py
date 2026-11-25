# Runs on the Sprite: leader_bench.py <label> <stream 0|1> [project id]. Logs in as
# judge (password from ~/voice/users.txt, never printed), sends 6 messages to
# the Leader of a throwaway project, prints ms to first text and first audio.
import http.cookiejar, json, os, sys, time, urllib.request
B = "http://localhost:8080"
label, stream = sys.argv[1], sys.argv[2] == "1"
pw = [l.split(":", 1)[1].strip() for l in open(os.path.expanduser("~/voice/users.txt")) if l.startswith("judge:")][0]
jar = http.cookiejar.CookieJar(); op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
op.open(B + "/login", data=f"name=judge&password={urllib.parse.quote(pw)}".encode())
def call(path, body=None, method=None):
    r = urllib.request.Request(B + path, data=None if body is None else json.dumps(body).encode(), method=method,
                               headers={"Content-Type": "application/json"})
    return op.open(r, timeout=300)
pid = sys.argv[3] if len(sys.argv) > 3 else json.load(call("/api/projects", {"name": "Latency bench", "brief": "A tiny CLI that prints the weather."}))["id"]
print("project", pid, file=sys.stderr)
Q = ["What should we build first?", "Give me a one line summary of the plan.", "What are the risks?",
     "How many tickets are on the board?", "What would you cut if we were short on time?", "Who should review the work?"]
for q in Q:
    t = time.time(); first = audio = None
    res = call(f"/api/projects/{pid}/leader" + ("?stream=1&speak=1" if stream else ""), {"text": q})
    if stream:
        for line in res:
            e = json.loads(line)
            if e["type"] == "delta" and first is None: first = (time.time() - t) * 1000
            if e["type"] == "audio" and audio is None: audio = (time.time() - t) * 1000
    else:
        res.read(); first = (time.time() - t) * 1000
    total = (time.time() - t) * 1000
    print(label, "first_text", round(first), "first_audio", round(audio) if audio else "-", "total", round(total), flush=True)
