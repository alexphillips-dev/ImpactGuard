package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/collector"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/server"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: impactguard <serve|analyze|collect-docker|validate|history|recovery> [flags]")
	}
	cmd := args[0]
	switch cmd {
	case "history":
		return runHistory(args[1:])
	case "recovery":
		return analyzeRecovery(args[1:])
	case "capture-unraid":
		return captureHost(args[1:])
	case "host-capture-worker":
		return hostCaptureWorker(args[1:])
	case "host-watch":
		return hostWatch(args[1:])
	case "host-watch-start":
		return hostWatchStart(args[1:])
	case "host-watch-stop":
		return hostWatchStop(args[1:])
	case "host-event":
		return hostEvent(args[1:])
	case "host-activity":
		return hostActivity(args[1:])
	case "web-api":
		return webWorker(args[1:])
	case "web-query":
		return runWebQuery(args[1:], os.Stdin, os.Stdout)
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fixture := fs.String("fixture", "fixtures/homelab.json", "graph file")
		listen := fs.String("listen", "127.0.0.1:8787", "loopback address only")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		g, err := graph.FromFile(*fixture)
		if err != nil {
			return err
		}
		return server.Listen(*listen, g)
	case "analyze":
		fs := flag.NewFlagSet("analyze", flag.ContinueOnError)
		fixture := fs.String("fixture", "fixtures/homelab.json", "graph file")
		node := fs.String("node", "pool:cache_apps", "selected node ID")
		scenario := fs.String("scenario", "failure", "failure|remove|update|migration|path_change|network_change")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		g, err := graph.FromFile(*fixture)
		if err != nil {
			return err
		}
		rep, err := analysis.AnalyzeAt(g, *node, *scenario, time.Now())
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(rep)
	case "validate":
		fs := flag.NewFlagSet("validate", flag.ContinueOnError)
		fixture := fs.String("fixture", "fixtures/homelab.json", "graph file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		g, err := graph.FromFile(*fixture)
		if err != nil {
			return err
		}
		fmt.Printf("valid graph: %d nodes, %d edges\n", len(g.Nodes), len(g.Edges))
		return nil
	case "collect-docker":
		fs := flag.NewFlagSet("collect-docker", flag.ContinueOnError)
		output := fs.String("output", "", "optional JSON output path; default stdout")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		g, err := collector.CollectDocker(context.Background())
		if err != nil {
			return err
		}
		var b []byte
		b, err = json.MarshalIndent(g, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		if *output == "" {
			_, err = os.Stdout.Write(b)
			return err
		}
		return os.WriteFile(*output, b, 0600)
	default:
		return fmt.Errorf("unknown command %q; use serve, analyze, validate, collect-docker, history, or recovery", cmd)
	}
}
