package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/tools/openslo2pyrra"
)

func main() {
	in := flag.String("in", "observability/slo/openslo", "directory of OpenSLO files")
	out := flag.String("out", "observability/slo/pyrra", "directory for Pyrra objects")
	flag.Parse()
	entries, err := os.ReadDir(*in)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(*in, e.Name()))
		if err != nil {
			fatal(err)
		}
		slos, err := openslo2pyrra.Convert(raw)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", e.Name(), err))
		}
		for _, slo := range slos {
			body, err := yaml.Marshal(slo)
			if err != nil {
				fatal(err)
			}
			path := filepath.Join(*out, slo.Metadata.Name+".yaml")
			if err := os.WriteFile(path, body, 0o644); err != nil {
				fatal(err)
			}
			fmt.Println(path)
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
