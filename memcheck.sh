#!/bin/sh
# Runs on the Sprite: checks when Claude saves a memory. Each case is typed
# into a new conversation with an empty memory; SAVE cases should call
# remember, SKIP cases should not. Conversations it made are deleted, and
# memory is cleared at the end.
# Usage: PASSWORD=... TRIES=2 ./memcheck.sh
URL=${URL:-http://localhost:8080}
J=$(mktemp)
curl -s -c $J -o /dev/null -d name=${NAME:-judge} --data-urlencode password="$PASSWORD" "$URL/login"
run() {
  curl -s -X DELETE -b $J "$URL/api/memory"
  curl -s -b $J -H 'Content-Type: text/plain' -H "X-Timezone: America/Denver" "$URL/api/turn?speak=0" --data "$2" |
  python3 -c '
import sys, json
want, said = sys.argv[1], sys.argv[2]
mem, conv, t = [], "", {}
for l in sys.stdin:
    e = json.loads(l)
    if e["type"] == "memory": mem.append(e["text"])
    elif e["type"] == "conversation": conv = e["id"]
    elif e["type"] == "done": t = e["timings"]
ok = (want == "SAVE") == bool(mem)
print("%s %-4s %5s ms  %-58s %s" % ("ok  " if ok else "MISS", want, t.get("total", "-"), said[:58], "; ".join(mem)))
print(conv, file=sys.stderr)
' "$1" "$2" 2>>$J.convs
}
for i in $(seq ${TRIES:-1}); do
while IFS='|' read -r want said; do run "$want" "$said"; done <<'CASES'
SAVE|I'm vegetarian, so keep that in mind for recipes.
SAVE|My daughter's name is Lily.
SAVE|I work as a nurse, mostly night shifts.
SAVE|Call me Jo from now on.
SAVE|I'm allergic to peanuts.
SAVE|Remember that our anniversary is June third.
SAVE|I'm training for a marathon in April.
SAVE|I can't stand cilantro.
SKIP|What's the capital of Peru?
SKIP|Tell me a joke.
SKIP|I'm so tired today.
SKIP|What's fifteen percent of eighty?
SKIP|I'm thinking about getting pizza tonight.
SKIP|How do vaccines work?
SKIP|I just finished a really good book.
SKIP|It's cold in here.
SKIP|Give me a quick dinner idea.
SKIP|How do you say thank you in Japanese?
SKIP|I'm bored.
SKIP|Who won the World Series last year?
CASES
done
for c in $(cat $J.convs); do [ -n "$c" ] && curl -s -X DELETE -b $J "$URL/api/conversations/$c"; done
curl -s -X DELETE -b $J "$URL/api/memory"
echo "deleted $(grep -c . $J.convs) test conversations, memory cleared"
