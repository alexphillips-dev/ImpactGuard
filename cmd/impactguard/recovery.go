package main

import (
	"encoding/json"
	"flag"
	"os"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/recovery"
)

func analyzeRecovery(args []string) error {
	fs := flag.NewFlagSet("recovery", flag.ContinueOnError)
	file := fs.String("fixture", "fixtures/homelab.json", "inventory snapshot")
	node := fs.String("node", "pool:cache_apps", "selected node ID")
	scenario := fs.String("scenario", "failure", "maintenance scenario")
	catalogPath := fs.String("catalog", "", "optional local backup evidence catalog")
	if err := fs.Parse(args); err != nil {
		return err
	}
	snapshot, err := graph.FromFile(*file)
	if err != nil {
		return err
	}
	now := time.Now()
	impact, err := analysis.AnalyzeAt(snapshot, *node, *scenario, now)
	if err != nil {
		return err
	}
	var catalog recovery.Catalog
	if *catalogPath != "" {
		f, err := os.Open(*catalogPath)
		if err != nil {
			return err
		}
		defer f.Close()
		catalog, err = recovery.DecodeCatalog(f)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(recovery.Build(snapshot, impact, catalog, now))
}
