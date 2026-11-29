package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCallerIdentity(t *testing.T) {
	cases := map[string]string{
		"": "",
		`By=spiffe://cluster.local/ns/mesh-demo/sa/inventory;Hash=ab;Subject="";URI=spiffe://cluster.local/ns/mesh-demo/sa/storefront`: "spiffe://cluster.local/ns/mesh-demo/sa/storefront",
		`URI=spiffe://a,By=x;URI=spiffe://cluster.local/ns/x/sa/b`:                                                                     "spiffe://cluster.local/ns/x/sa/b",
	}
	for in, want := range cases {
		if got := callerIdentity(in); got != want {
			t.Errorf("callerIdentity(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckoutCallsUpstream(t *testing.T) {
	inventory := httptest.NewServer(newHandler(config{service: "inventory"}, http.DefaultClient))
	defer inventory.Close()
	storefront := httptest.NewServer(newHandler(config{service: "storefront", upstream: inventory.URL}, http.DefaultClient))
	defer storefront.Close()

	resp, err := http.Get(storefront.URL + "/checkout")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var rep reply
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		t.Fatal(err)
	}
	if rep.Upstream == nil || rep.Upstream.Status != http.StatusOK {
		t.Fatalf("upstream not called: %+v", rep)
	}
	if rep.Caller != "none (no client certificate)" {
		t.Fatalf("caller %q", rep.Caller)
	}
}

func TestCheckoutUpstreamDenied(t *testing.T) {
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "RBAC: access denied", http.StatusForbidden)
	}))
	defer denied.Close()
	h := newHandler(config{service: "storefront", upstream: denied.URL}, http.DefaultClient)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/checkout", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
}
