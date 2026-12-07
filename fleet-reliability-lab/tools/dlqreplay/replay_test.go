package dlqreplay

import (
	"context"
	"strings"
	"testing"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

func TestReplaySkipsDuplicateMsgID(t *testing.T) {
	in := strings.NewReader("" +
		`{"subject":"fleet.v1.telemetry.lab.vdev-001","body":"{}","msg_id":"vdev-001:telemetry:1"}` + "\n" +
		`{"subject":"fleet.v1.telemetry.lab.vdev-001","body":"{}","msg_id":"vdev-001:telemetry:1"}` + "\n")
	mem := &sink.Memory{}
	n, err := Replay(context.Background(), in, mem)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(mem.Snapshot()) != 1 {
		t.Fatalf("n=%d recs=%d", n, len(mem.Snapshot()))
	}
}
