// Command chaosctl is the lab's failure-injection gate.
// `chaosctl check` exits non-zero for a target the lab does not own.
// The burn drill itself is tests/promtool/freshness_burn.test.yml.
package main

import (
	"fmt"
	"os"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/chaosctl"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: chaosctl check <name> [--owned] [--shared]")
		os.Exit(2)
	}
	if os.Args[1] != "check" || len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: chaosctl check <name> [--owned] [--shared]")
		os.Exit(2)
	}
	owned, shared := false, false
	for _, arg := range os.Args[3:] {
		switch arg {
		case "--owned":
			owned = true
		case "--shared":
			shared = true
		default:
			fmt.Fprintln(os.Stderr, "usage: chaosctl check <name> [--owned] [--shared]")
			os.Exit(2)
		}
	}
	labels := map[string]string{}
	if owned {
		labels["lab.fleet-reliability/owned"] = "true"
	}
	if err := chaosctl.Check(os.Args[2], labels, shared); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("allowed")
}
