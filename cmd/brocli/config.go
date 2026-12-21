package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"roblox-cli/internal/actions"
	"roblox-cli/resolve"
)

type launchConfig struct {
	headed       bool
	lowPower     bool
	stats        bool
	tui          bool
	byUser       bool
	printURL     bool
	actionsDir   string
	logsDir      string
	id           string
	vipServerURL string
	tokenFile    string
}

func parseArgs(args []string) (launchConfig, error) {
	const usage = "usage: brocli\n       brocli [--headed] [--full-speed] [--stats] [--no-tui] [--actions <dir>] [--logs <dir>] [--vip-server-url <url>] <place-id> [file-or-directory]\n       brocli [--headed] [--full-speed] [--stats] [--no-tui] [--actions <dir>] [--logs <dir>] --user <user-id> [file-or-directory]\n       brocli --print-url [--vip-server-url <url>] <place-id> <file>\n       brocli --print-url --user <user-id> <file>\n       brocli --favorite <place-id>\n       brocli login [--dir <folder>] [--force] <name>\n       choose .token or .tokens files interactively by default. --no-tui and --stats require a file"
	flags := flag.NewFlagSet("brocli", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	headed := flags.Bool("headed", false, "open a visible browser")
	tui := flags.Bool("tui", true, "show the live account dashboard")
	noTUI := flags.Bool("no-tui", false, "use plain log output")
	stats := flags.Bool("stats", false, "report session and host resource usage")
	fullSpeed := flags.Bool("full-speed", false, "use the normal viewport and animation rate")
	byUser := flags.Bool("user", false, "follow a player into their server")
	printURL := flags.Bool("print-url", false, "print each account's Web Play URL and exit")
	actionsDir := flags.String("actions", actions.DefaultDir(), "directory of .js action scripts for the dashboard")
	logsDir := flags.String("logs", "logs", `directory for each account's browser console log ("" to turn off)`)
	vipServerURL := flags.String("vip-server-url", "", "VIP server invite URL")
	if err := flags.Parse(args); err != nil {
		return launchConfig{}, errors.New(usage)
	}
	var vipSet, explicitTUI bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "tui" {
			explicitTUI = true
		}
		if f.Name == "vip-server-url" {
			vipSet = true
		}
	})
	if explicitTUI && *tui && *noTUI {
		return launchConfig{}, errors.New("choose either --tui or --no-tui")
	}
	interactive := *tui && !*noTUI && (!*stats || explicitTUI) && !*printURL
	args = flags.Args()
	prompt := interactive && len(args) == 0 && !*byUser && !vipSet
	if prompt {
		dir := "."
		if root, err := os.UserHomeDir(); err == nil {
			candidate := filepath.Join(root, ".config", "brocli")
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				dir = candidate
			}
		}
		args = []string{"", dir}
	}
	if interactive && len(args) == 1 {
		args = append(args, ".")
	}
	if len(args) != 2 || (*byUser && vipSet) {
		return launchConfig{}, errors.New(usage)
	}
	if vipSet && *vipServerURL == "" {
		return launchConfig{}, errors.New("empty VIP link")
	}
	cfg := launchConfig{
		headed:       *headed,
		stats:        *stats,
		tui:          interactive,
		lowPower:     !*headed && !*fullSpeed,
		byUser:       *byUser,
		printURL:     *printURL,
		actionsDir:   *actionsDir,
		logsDir:      *logsDir,
		id:           args[0],
		vipServerURL: *vipServerURL,
		tokenFile:    args[1],
	}
	if !cfg.byUser && !prompt {
		if _, err := resolve.PlaceURL(cfg.id); err != nil {
			return launchConfig{}, err
		}
	}
	return cfg, nil
}
