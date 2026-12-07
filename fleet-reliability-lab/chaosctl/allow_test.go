package chaosctl

import "testing"

func TestRefusesSharedAndUnlabelled(t *testing.T) {
	if err := Check("postgres", map[string]string{"lab.fleet-reliability/owned": "true"}, true); err == nil {
		t.Fatal("shared postgres must be refused")
	}
	if err := Check("emqx", nil, false); err == nil {
		t.Fatal("unlabelled emqx must be refused")
	}
	if err := Check("emqx", map[string]string{"lab.fleet-reliability/owned": "true"}, false); err != nil {
		t.Fatal(err)
	}
}
