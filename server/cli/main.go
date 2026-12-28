package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/irandigitalresistance/colt/internal/command"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/internal/transfer"
	"github.com/irandigitalresistance/colt/methods"
)

const usage = "colt-server <init|profiles|serve|vpn|stats|logs|fault|archive|archives|verify-archive|version> [options]"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	command.MainError(run(ctx, os.Args[1:]))
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "init", "profiles", "serve", "fault":
		return service(ctx, args[0], args[1:])
	case "vpn":
		return vpnCommand(ctx, args[1:])
	case "stats":
		return stats(ctx, args[1:])
	case "logs":
		return command.Logs("colt-server", ".colt-server", args[1:])
	case "archive":
		return archive(args[1:])
	case "archives", "verify-archive":
		return archives(args[0], args[1:])
	case "version", "--version":
		fmt.Println("colt-server", command.Version)
		return nil
	default:
		return errors.New(usage)
	}
}

func service(ctx context.Context, action string, args []string) error {
	flags := command.Flags("colt-server " + action)
	root := flags.String("state", ".colt-server", "private server state directory")
	switch action {
	case "init":
		address := flags.String("address", "127.0.0.1", "loopback or private IPv4 server address")
		dns := flags.String("dns", "", "optional loopback or private IPv4 DNS fixture")
		h1 := flags.Uint("h1-port", 18443, "HTTP/1.1 fixture port")
		h2 := flags.Uint("h2-port", 18444, "HTTP/2 fixture port")
		timeout := flags.Duration("request-timeout", 500*time.Millisecond, "default client request deadline")
		retry := flags.Duration("retry", 150*time.Millisecond, "default pause after all paths fail")
		if err := command.Parse(flags, args); err != nil {
			return err
		}
		if *h1 == 0 || *h2 == 0 || *h1 > 65535 || *h2 > 65535 {
			return errors.New("choose valid lab endpoint ports")
		}
		endpoints := []profile.Endpoint{}
		for _, path := range methods.Paths() {
			switch path.ID {
			case "https-h1":
				path.Port = uint16(*h1)
			case "https-h2":
				path.Port = uint16(*h2)
			}
			endpoints = append(endpoints, profile.Endpoint{Method: path.ID, Port: path.Port})
		}
		return profile.Init(*root, *address, *dns, endpoints,
			profile.Defaults{RequestMillis: timeout.Milliseconds(), RetryMillis: retry.Milliseconds()})
	case "profiles":
		out := flags.String("out", ".colt-profiles", "private output directory")
		clients := flags.String("clients", "", "comma-separated client labels")
		count := flags.Int("count", 0, "generate generic labels for this many clients")
		if err := command.Parse(flags, args); err != nil {
			return err
		}
		names := command.CSV(*clients)
		if *count < 0 || *count > 189 || (*count != 0 && len(names) != 0) {
			return errors.New("choose either client labels or a count from 1 to 189")
		}
		for i := 1; i <= *count; i++ {
			names = append(names, "client-"+strconv.Itoa(i))
		}
		if len(names) == 0 {
			names = []string{command.DefaultClient}
		}
		if err := profile.Issue(*root, *out, names); err != nil {
			return err
		}
		return command.Output("", map[string]int{"created_profiles": len(names)})
	case "fault":
		method := flags.String("method", "all", "synthetic lab path to affect")
		scope := flags.String("client", "", "apply only to this lab client")
		mode := flags.String("mode", "ready", "ready, unavailable or delay")
		delay := flags.Duration("delay", 0, "synthetic reply delay")
		if err := command.Parse(flags, args); err != nil {
			return err
		}
		return transfer.SetFault(*root, transfer.Fault{Path: *method, Client: *scope, Mode: *mode, DelayMS: delay.Milliseconds()})
	default:
		logMax := flags.Int64("log-max-mb", 0, "retained event limit in decimal MB (default 50)")
		if err := command.Parse(flags, args); err != nil {
			return err
		}
		logBytes, err := evidence.LogBytes(*logMax)
		if err != nil {
			return err
		}
		return transfer.ServeWithLogLimit(ctx, *root, logBytes, func() { fmt.Println("COLT lab server ready") })
	}
}

func archive(args []string) error {
	flags := command.Flags("colt-server archive")
	dir := flags.String("directory", ".colt-archive", "private archive location")
	id := flags.String("experiment", "demo", "closed experiment label")
	quota := flags.Int64("quota-mib", 8192, "combined archive size limit in MiB")
	var files command.StringList
	flags.Var(&files, "file", "archive entry and source path in name=path form, repeat for each file")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	if *quota < 1 || *quota > 1048576 {
		return errors.New("choose an archive allowance in MiB from 1 to 1048576")
	}
	inputs := make([]evidence.ArchiveInput, 0, len(files))
	for _, spec := range files {
		name, path, ok := strings.Cut(spec, "=")
		if !ok || path == "" {
			return errors.New("use --file name=path for each closed recording file")
		}
		inputs = append(inputs, evidence.ArchiveInput{Name: name, Path: path})
	}
	item, err := evidence.Archive(*dir, *id, inputs, *quota*1024*1024)
	if err != nil {
		return err
	}
	return command.Output("", item)
}

func archives(action string, args []string) error {
	flags := command.Flags("colt-server " + action)
	if action == "verify-archive" {
		path := flags.String("file", "", "archive file to read and verify")
		if err := command.Parse(flags, args); err != nil {
			return err
		}
		m, err := evidence.VerifyArchive(*path)
		if err != nil {
			return err
		}
		return command.Output("", m)
	}
	dir := flags.String("directory", ".colt-archive", "private archive directory")
	id := flags.String("experiment", "", "filter by experiment label")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	all, err := evidence.ListArchives(*dir)
	if err != nil {
		return err
	}
	items := []evidence.ArchiveIndex{}
	for _, entry := range all {
		if *id == "" || entry.Experiment == *id {
			items = append(items, entry)
		}
	}
	return command.Output("", items)
}
