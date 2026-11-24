# Runs on the Sprite: times Deepgram synthesis at speeds 1.0, 1.35 and 1.5,
# interleaved, on short opening chunks. Usage:
# DEEPGRAM_BASE=<gateway url> python3 tts_ab.py
import json, os, statistics, time, urllib.request
D = os.environ["DEEPGRAM_BASE"]
T = ["Mount Elbrus, in Russia.", "Try a simple garlic chicken stir-fry", "Mostly because of scattering.",
     "Keep your bedroom cool,", "A black hole is a region of space"]
arms = ["", "1.35", "1.5"]
res = {a: [] for a in arms}; fails = {a: 0 for a in arms}
for rnd in range(4):
    for i, t in enumerate(T):
        for k in range(3):
            a = arms[(i + rnd + k) % 3]
            q = "model=aura-2-thalia-en&encoding=mp3" + ("&speed=" + a if a else "")
            r = urllib.request.Request(D + "/v1/speak?" + q, data=json.dumps({"text": t}).encode(), headers={"Content-Type": "application/json"}, method="POST")
            s = time.time()
            try: urllib.request.urlopen(r, timeout=30).read(); res[a].append((time.time() - s) * 1000)
            except Exception as e: fails[a] += 1; print("fail", a or "1.0", e)
for a, v in res.items():
    v = sorted(v); print("speed=%-4s n=%d p50 %.0f p90 %.0f max %.0f" % (a or "1.0", len(v), statistics.median(v), v[int(len(v)*.9)], v[-1]), "failed", fails[a])
