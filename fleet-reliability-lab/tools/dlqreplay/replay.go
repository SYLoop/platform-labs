// Package dlqreplay republishes JSON lines captured from the bridge DLQ.
// It does not talk to NATS itself; the caller supplies a sink.
package dlqreplay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

// Line is one DLQ record. Body is the original payload bytes as a JSON string.
type Line struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
	MsgID   string `json:"msg_id"`
}

// Replay publishes each line once. A repeated msg_id in the same file is skipped.
func Replay(ctx context.Context, r io.Reader, pub sink.Sink) (int, error) {
	seen := map[string]struct{}{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var line Line
		if err := json.Unmarshal(raw, &line); err != nil {
			return n, fmt.Errorf("line: %w", err)
		}
		if line.MsgID != "" {
			if _, ok := seen[line.MsgID]; ok {
				continue
			}
			seen[line.MsgID] = struct{}{}
		}
		if err := pub.Publish(ctx, sink.Message{Subject: line.Subject, Body: []byte(line.Body), MsgID: line.MsgID}); err != nil {
			return n, err
		}
		n++
	}
	return n, sc.Err()
}
