package winservice

import (
	"os"
	"testing"
)

// Only use the disposable hosted Windows runner. The rule targets the transient
// Go test executable, which never listens on these ports.
func TestHubFirewallLifecycle(t *testing.T) {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Skip("requires a disposable Windows runner")
	}
	local, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	if status, err := local.Status(); err != nil || status.Registered {
		t.Fatal("requires no registered service", err)
	}
	cleanup := func() {
		if _, err := local.firewall(firewallRequest{}, true); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(cleanup)
	for _, req := range []firewallRequest{{34178, 2}, {34179, 3}, {34179, 0}, {34178, 2}, {}} {
		before, err := local.firewall(req, false)
		if err != nil || !before.Change {
			t.Fatalf("expected change for %v: %+v %v", req, before, err)
		}
		if _, err := local.firewall(req, true); err != nil {
			t.Fatalf("apply %v: %v", req, err)
		}
		after, err := local.firewall(req, false)
		if err != nil || after.Change || after.State == "Not configured" {
			t.Fatalf("readback for %v: %+v %v", req, after, err)
		}
	}
}
