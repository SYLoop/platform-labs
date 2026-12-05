// Package compliance verifies the audit hash chain (the same
// computation as the acp_audit_chain() trigger in 0003_audit.sql).
package compliance

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

// EntryHash recomputes one row's hash from its predecessor's.
func EntryHash(prev []byte, e store.AuditEntry) []byte {
	s := strings.Join([]string{e.TenantID.String(), strconv.FormatInt(e.TSMillis, 10), e.Actor, e.ActorRole, e.Action,
		e.ResourceType, e.ResourceID, e.RequestID, e.DetailText}, "|")
	h := sha256.New()
	h.Write(prev)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// Verifier checks a stream of entries in id order.
type Verifier struct {
	prev    []byte
	started bool
	N       int
}

// Next verifies one entry: its prev_hash must equal the previous
// entry's hash (empty for the first) and its hash must recompute.
func (v *Verifier) Next(e store.AuditEntry) error {
	if v.started && !bytes.Equal(e.PrevHash, v.prev) {
		return fmt.Errorf("audit entry %d: prev_hash does not match entry %d", e.ID, e.ID-1)
	}
	if !v.started && len(e.PrevHash) != 0 {
		// Export starts at the tenant's first entry; a non-empty
		// prev_hash there means rows before it were removed.
		return fmt.Errorf("audit entry %d: chain does not start at genesis", e.ID)
	}
	if got := EntryHash(e.PrevHash, e); !bytes.Equal(got, e.Hash) {
		return fmt.Errorf("audit entry %d: hash mismatch (row altered)", e.ID)
	}
	v.prev, v.started = e.Hash, true
	v.N++
	return nil
}

// Head returns the last verified hash.
func (v *Verifier) Head() []byte { return v.prev }
