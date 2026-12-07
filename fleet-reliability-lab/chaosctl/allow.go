// Package chaosctl refuses any target that the lab does not own, and never
// touches a shared-services container.
package chaosctl

import "fmt"

// ErrRefused is returned when a target is outside the lab.
type ErrRefused struct{ Reason string }

func (e ErrRefused) Error() string { return e.Reason }

// Check allows a target only when it carries the lab ownership label and is
// not a shared-services container.
func Check(name string, labels map[string]string, sharedService bool) error {
	if sharedService {
		return ErrRefused{Reason: fmt.Sprintf("%s is a shared-services container; chaosctl will not stop, pause, or restart it", name)}
	}
	if labels["lab.fleet-reliability/owned"] != "true" {
		return ErrRefused{Reason: fmt.Sprintf("%s is missing lab.fleet-reliability/owned=true", name)}
	}
	return nil
}
