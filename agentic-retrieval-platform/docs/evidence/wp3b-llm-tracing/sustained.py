import json, sys, time, urllib.request, concurrent.futures as cf
Q = ["How do canary rollouts reduce deployment risk?", "How does pgvector store embeddings and search them?",
     "What is hybrid retrieval and how are results merged?", "How does Argo CD keep cluster state in sync with Git?",
     "What can Redis be used for besides caching?", "How is a RAG system evaluated?"]
users = ["alice", "bob", "seongbin"]
end = time.time() + float(sys.argv[1]); tag = sys.argv[2]
def worker(w):
    n, acts, cost = 0, {}, 0.0
    while time.time() < end:
        i = w * 100000 + n
        body = json.dumps({"question": Q[i % 6], "session_id": f"{tag}-{w}-{n}", "user_id": users[(w + n) % 3]}).encode()
        d = json.loads(urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:18000/query", data=body,
                       headers={"Content-Type": "application/json"}), timeout=120).read())
        for a in d["usage"]["budget_actions"]: acts[a] = acts.get(a, 0) + 1
        cost += d["usage"]["cost_usd"]; n += 1
    return n, acts, cost
with cf.ThreadPoolExecutor(4) as ex: res = list(ex.map(worker, range(4)))
acts = {}
for _, a, _ in res:
    for k, v in a.items(): acts[k] = acts.get(k, 0) + v
print(tag, "requests", sum(r[0] for r in res), "actions", acts, "cost_sum", round(sum(r[2] for r in res), 6))
