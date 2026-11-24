# Runs on the Sprite: times Deepgram transcription with and without
# smart_format, interleaved, on 20 synthesized questions. Usage:
# DEEPGRAM_BASE=<gateway url> python3 stt_ab.py
import json, os, statistics, time, urllib.request
D = os.environ["DEEPGRAM_BASE"]
Q = ["What is the tallest mountain in Europe?", "How far away is the moon?", "Give me a quick tip for sleeping better.",
 "Why is the sky blue?", "What should I cook for dinner tonight?", "Set a reminder for three thirty tomorrow.",
 "Who wrote Pride and Prejudice?", "How many ounces are in a pound?", "What's the weather usually like in Seattle in March?",
 "Tell me a fun fact about octopuses.", "What year did the Berlin Wall fall?", "How do I convert Celsius to Fahrenheit?",
 "Recommend a good science fiction book.", "What is the capital of Australia?", "How long should I boil an egg?",
 "Explain what a black hole is in one sentence.", "What's twelve percent of eighty five dollars?", "Spell the word necessary.",
 "What time zone is Denver in?", "Can you suggest a name for a golden retriever puppy?"]
def post(path, body, ctype):
    r = urllib.request.Request(D + path, data=body, headers={"Content-Type": ctype}, method="POST")
    return urllib.request.urlopen(r, timeout=30).read()
wavs = [post("/v1/speak?model=aura-2-thalia-en&encoding=linear16&container=wav&sample_rate=16000", json.dumps({"text": q}).encode(), "application/json") for q in Q]
res = {"on": [], "off": []}
for rnd in range(2):
    for i, w in enumerate(wavs):
        order = ["on", "off"] if (i + rnd) % 2 == 0 else ["off", "on"]
        for arm in order:
            qs = "model=nova-3&language=en" + ("&smart_format=true" if arm == "on" else "")
            t = time.time(); b = post("/v1/listen?" + qs, w, "audio/wav"); d = (time.time() - t) * 1000
            tx = json.loads(b)["results"]["channels"][0]["alternatives"][0]["transcript"]
            res[arm].append(d)
            if rnd == 0: print("%-3s %5.0f ms  %s" % (arm, d, tx))
for arm, v in res.items():
    v = sorted(v); print("%s n=%d p50 %.0f p90 %.0f max %.0f mean %.0f" % (arm, len(v), statistics.median(v), v[int(len(v)*.9)], v[-1], statistics.mean(v)))
