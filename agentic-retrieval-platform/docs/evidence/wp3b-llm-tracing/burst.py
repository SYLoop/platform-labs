import json, sys, time, urllib.request, concurrent.futures as cf
Q = ["How do canary rollouts reduce deployment risk?", "How does pgvector store embeddings and search them?",
     "What is hybrid retrieval and how are results merged?", "How does Argo CD keep cluster state in sync with Git?",
     "What can Redis be used for besides caching?", "How is a RAG system evaluated?"]
users = ["alice", "bob", "seongbin"]
def one(i):
    body = json.dumps({"question": Q[i % len(Q)], "session_id": f"burst-{i}", "user_id": users[i % 3]}).encode()
    r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:18000/query", data=body,
                               headers={"Content-Type": "application/json"}), timeout=120)
    d = json.loads(r.read()); return d["usage"]["budget_actions"], d["usage"]["cost_usd"], d["trace_id"]
n = int(sys.argv[1]); out = []
with cf.ThreadPoolExecutor(4) as ex:
    for res in ex.map(one, range(n)): out.append(res)
acts = {}
for a, c, t in out:
    for x in a: acts[x] = acts.get(x, 0) + 1
print("requests", n, "actions", acts, "cost_sum", round(sum(c for _, c, _ in out), 6))
first = {}
for a, c, t in out:
    for x in a: first.setdefault(x, t)
print("first trace per action", first)
