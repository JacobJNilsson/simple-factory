// Command sfy runs coding agents as interactive sessions in terminal panes.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/JacobJNilsson/simple-factory/internal/cli"
	"github.com/JacobJNilsson/simple-factory/internal/config"
	"github.com/JacobJNilsson/simple-factory/internal/envrun"
	"github.com/JacobJNilsson/simple-factory/internal/protocol"
	"github.com/JacobJNilsson/simple-factory/internal/up"
)

// version is the release version. The release build sets it with -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	// The exit code is the process result, so main exits with it after run returns.
	a := app{getenv: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	a.start = func(mode up.Mode) error {
		return up.Command(os.Environ(), os.Getenv, os.Stdout, os.Stderr, mode)
	}
	a.leadStatus = func(ready bool) error { return up.LeadStatus(os.Getenv, os.Stdout, ready) }
	os.Exit(a.run(os.Args[1:]))
}

// app holds what the commands need, so a test can replace the start.
type app struct {
	getenv         func(string) string
	stdin          io.Reader
	stdout, stderr io.Writer
	// start starts the sfy process, and the lead unless the mode says headless.
	start func(mode up.Mode) error
	// leadStatus prints whether the lead runs, or with ready whether it runs and proved its start.
	leadStatus func(ready bool) error
}

// handFlag is a flag that run parses by hand, outside the forms of package cli.
type handFlag struct {
	command, flag string
	// unlisted marks a command that the usage leaves out on purpose.
	unlisted bool
}

// handFlags lists every flag that run parses by hand, so a test checks that the usage names each one.
var handFlags = []handFlag{
	{command: "up", flag: "--headless"},
	{command: "up", flag: "--new-factory"},
	{command: "up", flag: "--with"},
	{command: "restart", flag: "--update"},
	{command: "restart", flag: "--headless"},
	{command: "lead status", flag: "--ready"},
	{command: "factories", flag: "--json"},
	{command: "config", flag: "--json"},
	{command: "factory-folder", flag: "--create", unlisted: true},
	{command: "factory-folder", flag: "--check", unlisted: true},
	{command: "factory-folder", flag: "--exact", unlisted: true},
}

// folderModes maps the arguments of sfy factory-folder to its mode.
var folderModes = map[string]up.FolderMode{
	"": up.FindFolder, "--create": up.CreateFolder, "--check": up.CheckFolder,
	"--create --exact": up.CreateExactFolder, "--exact --create": up.CreateExactFolder,
	"--check --exact": up.CheckExactFolder, "--exact --check": up.CheckExactFolder,
}

// folderUsage is the usage line of sfy factory-folder, which the usage of sfy leaves out.
const folderUsage = "usage: sfy factory-folder [--create | --check] [--exact]"

// noFactory lists the commands that need no factory folder, so a failed factory lookup does not stop them.
var noFactory = []string{"--version", "help", "--help", "-h", "run", "hooks", "factories", "features"}

func (a app) run(args []string) int {
	// Help comes first, so a command line that asks for it starts nothing and writes nothing.
	if usage, ok := cli.Help(args); ok {
		_, _ = io.WriteString(a.stdout, usage)
		return 0
	}
	if len(args) == 0 || args[0] == "up" {
		var flags []string
		if len(args) > 1 {
			flags = args[1:]
		}
		flags, with, valued := cutWith(flags)
		set, ok := flagSet(flags, "--headless", "--new-factory")
		if !ok || !valued {
			return cli.Misuse(a.stderr, "usage: sfy up [--headless] [--new-factory] [--with <folder>]...")
		}
		// An agent that runs sfy by accident must not start a second sfy. A registered agent counts as an agent.
		if cli.Agent(a.getenv) != "" {
			cli.PrintUsage(a.stderr)
			return 1
		}
		return a.report(a.start(up.Mode{Headless: set["--headless"], NewFactory: set["--new-factory"], With: with}))
	}
	// The environment can be faked, so the allow rules of the settings are the real barrier. This check backs them up.
	switch args[0] {
	case "run", "serve", "register", "restart", "config", "factory-folder", "label", "factories", "pause", "resume":
		if cli.Restricted(a.getenv) {
			return a.report(cli.ErrRestricted)
		}
	}
	// Home falls back to the default factory when the lookup fails, so a command reports a failed lookup here.
	// Only factory-folder --create makes a factory, so it skips the lookup like up does. factory-folder --check reports a failed lookup itself.
	// sfy restart looks up its factory itself, so a failed lookup can name the factories of other name prefixes.
	// The user hook runs in every Claude session of the user and tries each factory of the folder itself.
	mode, known := folderModes[strings.Join(args[1:], " ")]
	ownLookup := args[0] == "factory-folder" && known && mode != up.FindFolder
	userHook := len(args) > 1 && args[0] == "hook" && args[1] == "--user"
	if !slices.Contains(noFactory, args[0]) && !ownLookup && !userHook && args[0] != "restart" {
		if _, err := config.Lookup(a.getenv); err != nil {
			return a.report(err)
		}
	}
	// sfy lead status runs in the CLI, so it answers with the new binary while an older sfy process runs.
	if len(args) >= 2 && args[0] == "lead" && args[1] == "status" {
		return a.runLeadStatus(args[2:])
	}
	switch args[0] {
	case "--version", "help", "--help", "-h", "serve":
		if len(args) > 1 {
			return cli.Misuse(a.stderr, fmt.Sprintf("%s takes no arguments", args[0]))
		}
	}
	switch args[0] {
	case "--version":
		_, _ = fmt.Fprintln(a.stdout, version)
		return 0
	case "help", "--help", "-h":
		cli.PrintUsage(a.stdout)
		return 0
	case "features":
		set, ok := flagSet(args[1:], "--json")
		if !ok {
			return cli.Misuse(a.stderr, "usage: sfy features [--json]")
		}
		if set["--json"] {
			return a.report(up.Features(a.getenv, a.stdout, version))
		}
		for _, name := range protocol.Features() {
			_, _ = fmt.Fprintln(a.stdout, name)
		}
		return 0
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		// After the first signal the default action returns, so a second signal ends the process.
		go func() {
			<-ctx.Done()
			stop()
		}()
		return a.report(up.Serve(ctx, a.getenv, a.stderr, version))
	case "config":
		return a.runConfig(args[1:])
	case "factories":
		set, ok := flagSet(args[1:], "--json")
		if !ok {
			return cli.Misuse(a.stderr, "usage: sfy factories [--json]")
		}
		if set["--json"] {
			return a.report(up.FactoriesJSON(a.getenv, a.stdout))
		}
		return a.report(up.Factories(a.getenv, a.stdout))
	case "label":
		return a.runLabel(args[1:])
	case "factory-folder":
		if !known {
			return a.report(errors.New(folderUsage))
		}
		err := up.FactoryFolder(a.getenv, a.stdout, a.stderr, mode)
		if errors.Is(err, up.ErrNoFactory) {
			return cli.ExitNoFactory
		}
		return a.report(err)
	case "run":
		// On success the process becomes the command, so run returns only on an error.
		return a.report(envrun.Run(args[1:]))
	case "register":
		if len(args) > 1 {
			return cli.Misuse(a.stderr, "register takes no arguments")
		}
		// A started agent has its role already, and only a session that sfy did not start registers.
		if a.getenv("SFY_AGENT") != "" {
			cli.PrintUsage(a.stderr)
			return 1
		}
		return a.report(up.Register(os.Environ(), a.getenv, a.stdout, a.stderr))
	case "hooks":
		if len(args) != 2 || args[1] != "install" {
			return cli.Misuse(a.stderr, "usage: sfy hooks install")
		}
		if cli.Agent(a.getenv) != "" {
			cli.PrintUsage(a.stderr)
			return 1
		}
		return a.report(up.InstallHooks(a.getenv, a.stdout))
	case "restart":
		set, ok := flagSet(args[1:], "--update", "--headless")
		if !ok {
			return a.report(fmt.Errorf("usage: sfy restart [--update] [--headless]"))
		}
		return a.report(up.Restart(os.Environ(), cli.WithIdentity(a.getenv), a.stdout, a.stderr, version, set["--update"], set["--headless"]))
	}
	return cli.Run(args, a.getenv, a.stdin, a.stdout, a.stderr)
}

// runLeadStatus runs sfy lead status for the operator and the lead. flags may hold only --ready.
func (a app) runLeadStatus(flags []string) int {
	if cli.Restricted(a.getenv) {
		return a.report(cli.ErrRestricted)
	}
	set, ok := flagSet(flags, "--ready")
	if !ok {
		return cli.Misuse(a.stderr, "usage: sfy lead status [--ready]")
	}
	return a.report(a.leadStatus(set["--ready"]))
}

// runLabel runs sfy label. Only an empty argument or --clear removes the label, so a call without words changes nothing.
func (a app) runLabel(words []string) int {
	var err error
	switch {
	case len(words) == 0:
		err = up.ShowLabel(a.getenv, a.stdout)
	case len(words) == 1 && words[0] == "--clear":
		err = up.Label(a.getenv, a.stdout, "")
	case len(words) == 1 && words[0] == "--undo":
		err = up.UndoLabel(a.getenv, a.stdout)
	default:
		text, ok := cli.TextWords(words)
		if !ok || len(text) == 0 {
			return cli.Misuse(a.stderr, "usage: sfy label [<text>] [--clear] [--undo]")
		}
		err = up.Label(a.getenv, a.stdout, strings.Join(text, " "))
	}
	var invalid *up.InvalidLabelError
	if errors.As(err, &invalid) {
		return cli.Misuse(a.stderr, err.Error())
	}
	return a.report(err)
}

// runConfig runs sfy config. flags may be empty or hold one of --json and --env-tokens.
func (a app) runConfig(flags []string) int {
	switch {
	case len(flags) == 0:
		return a.report(up.ShowConfig(a.getenv, a.stdout, a.stderr))
	case len(flags) == 1 && flags[0] == "--json":
		return a.report(up.ShowConfigJSON(a.getenv, a.stdout, a.stderr))
	case len(flags) == 1 && flags[0] == "--env-tokens":
		return a.report(up.ShowEnvTokens(a.getenv, a.stdout, a.stderr))
	}
	return cli.Misuse(a.stderr, "usage: sfy config [--json | --env-tokens]")
}

// cutWith takes each pair of --with and a folder out of args, and returns the other words and the folders in order.
// It reports false for a --with without a folder.
func cutWith(args []string) (rest, folders []string, ok bool) {
	for i := 0; i < len(args); i++ {
		if args[i] != "--with" {
			rest = append(rest, args[i])
			continue
		}
		i++
		if i == len(args) || args[i] == "" || strings.HasPrefix(args[i], "--") {
			return nil, nil, false
		}
		folders = append(folders, args[i])
	}
	return rest, folders, true
}

// flagSet reads args as flags from names, in any order. It reports false for any other word and for a repeated flag.
func flagSet(args []string, names ...string) (map[string]bool, bool) {
	set := map[string]bool{}
	for _, arg := range args {
		if !slices.Contains(names, arg) || set[arg] {
			return nil, false
		}
		set[arg] = true
	}
	return set, true
}

func (a app) report(err error) int {
	if err != nil {
		_, _ = fmt.Fprintf(a.stderr, "sfy: %v\n", err)
		return 1
	}
	return 0
}
