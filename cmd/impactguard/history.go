package main

import (
	"encoding/json"
	"errors"
	"flag"
	"os"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
)

func runHistory(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: impactguard history <init|list|save|diff> [flags]")
	}
	fs := flag.NewFlagSet("history "+args[0], flag.ContinueOnError)
	dir := fs.String("dir", "/run/impactguard/history", "local snapshot history directory")
	switch args[0] {
	case "init":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if !explicitHistoryDir(fs) || fs.NArg() != 0 {
			return errors.New("provide an explicit -dir for private history")
		}
		return history.NewPrivateStore(*dir).Init()
	case "list":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		listing, err := history.NewStore(*dir).List()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(listing)
	case "save":
		fixture := fs.String("fixture", "", "inventory JSON to record")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *fixture == "" || !explicitHistoryDir(fs) || fs.NArg() != 0 {
			return errors.New("provide an initialized -dir and -fixture with an inventory snapshot")
		}
		g, err := graph.FromFile(*fixture)
		if err != nil {
			return err
		}
		entry, err := history.NewPrivateStore(*dir).Save(g)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(entry)
	case "diff":
		before := fs.String("before", "", "base snapshot ID from history list")
		after := fs.String("after", "", "comparison snapshot ID from history list")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		store := history.NewStore(*dir)
		base, err := store.Load(*before)
		if err != nil {
			return err
		}
		comparison, err := store.Load(*after)
		if err != nil {
			return err
		}
		report, err := history.Diff(base, comparison)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	default:
		return errors.New("unknown history command")
	}
}

func explicitHistoryDir(flags *flag.FlagSet) bool {
	var found bool
	flags.Visit(func(flag *flag.Flag) { found = found || flag.Name == "dir" })
	return found
}
