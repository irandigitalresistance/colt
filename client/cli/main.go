package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/irandigitalresistance/colt/internal/bale"
	"github.com/irandigitalresistance/colt/internal/command"
	"github.com/irandigitalresistance/colt/internal/diagnostics"
	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
	"github.com/irandigitalresistance/colt/internal/experiment"
	"github.com/irandigitalresistance/colt/internal/methodtest"
	"github.com/irandigitalresistance/colt/internal/multipath"
	"github.com/irandigitalresistance/colt/internal/profile"
	"github.com/irandigitalresistance/colt/internal/transfer"
	"github.com/irandigitalresistance/colt/internal/vpnprofile"
	"github.com/irandigitalresistance/colt/methods"
)

const usage = "colt-client <enhance|connect|test-all-methods|generate-diagnostics|check|run|logs|report|matrix|catalog|version> [options]"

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
	case "enhance":
		return enhanceProfile(args[1:])
	case "generate-diagnostics":
		flags := command.Flags("colt-client generate-diagnostics")
		grant := flags.String("bale-grant", "", "optional private client BALE meeting grant")
		file := flags.String("profile", "", "private VPN .colt configuration (disconnect the VPN first)")
		dir := flags.String("output", ".colt-client/diagnostics", "private report folder (keeps newest three ZIPs)")
		minutes := flags.Int("minutes", 5, "observation period, 5 or 10 minutes")
		isp := flags.Bool("isp", false, "optional ASN lookup via ipwho.is, which sees your public IP")
		echo := flags.Bool("ping", false, "send three pings to the gateway to estimate return hops")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		data, err := vpnprofile.Read(*file)
		if err != nil {
			return errors.New("could not read the .colt profile")
		}
		path, err := diagnostics.Run(bale.WithFile(ctx, *grant), data, *dir, diagnostics.Options{Minutes: *minutes, ISP: *isp, Echo: *echo, Progress: func(msg string) { fmt.Fprintln(os.Stderr, msg) }})
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	case "connect":
		flags := command.Flags("colt-client connect")
		grant := flags.String("bale-grant", "", "optional private client BALE meeting grant")
		file := flags.String("profile", "", "private v2 .colt configuration")
		port := flags.Uint("local-port", 0, "use a local SOCKS5 listener on 127.0.0.1 instead of device routing")
		if err := command.Parse(flags, args[1:]); err != nil {
			return err
		}
		if *port > 65535 {
			return errors.New("invalid local port")
		}
		data, err := vpnprofile.Read(*file)
		if err != nil {
			return errors.New("could not read the .colt profile")
		}
		p, err := multipath.Parse(data)
		if err != nil {
			return err
		}
		return multipath.Connect(bale.WithFile(ctx, *grant), p, uint16(*port), func(s multipath.Selection) { fmt.Println(s.String()) })
	case "test-all-methods", "check", "run":
		return client(ctx, args[0], args[1:])
	case "report":
		return report(args[1:])
	case "logs":
		return command.Logs("colt-client", ".colt-client", args[1:])
	case "matrix":
		return matrix(args[1:])
	case "catalog":
		return methods.PrintCatalog(os.Stdout)
	case "version", "--version":
		fmt.Println("colt-client", command.Version)
		return nil
	default:
		return errors.New(usage)
	}
}

func client(ctx context.Context, action string, args []string) error {
	flags := command.Flags("colt-client " + action)
	file := flags.String("profile", "", "private .colt configuration")
	state := flags.String("state", ".colt-client", "private client state directory")
	name := flags.String("experiment", "demo", "experiment label")
	dest := flags.String("output", "", "write result JSON to a file")
	logMax := flags.Int64("log-max-mb", 0, "retained event limit in decimal MB (default 50)")
	var grant string
	if action == "test-all-methods" {
		flags.StringVar(&grant, "bale-grant", "", "optional private client BALE meeting grant")
	}
	var id, direction, condition, paths *string
	var size *int64
	var timeout, retry, pace, deadline *time.Duration
	if action == "run" {
		id = flags.String("id", "transfer", "stable transfer label")
		direction = flags.String("direction", "download", "upload or download")
		condition = flags.String("condition", "baseline", "recorded experiment condition")
		paths = flags.String("paths", "", "ordered subset of standard fixture paths")
		size = flags.Int64("bytes", 1<<20, "synthetic file length")
		timeout = flags.Duration("request-timeout", 0, "override the per-request deadline")
		retry = flags.Duration("retry", 0, "pause after all selected paths fail")
		pace = flags.Duration("pace", 0, "pause between fixture chunks for experiments")
		deadline = flags.Duration("deadline", 0, "end this invocation after this interval, preserving state")
	}
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("pass a private .colt file with --profile")
	}
	if action == "test-all-methods" {
		if *dest != "" && *dest != "-" {
			source, sourceErr := os.Stat(*file)
			target, targetErr := os.Stat(*dest)
			if sourceErr == nil && targetErr == nil && os.SameFile(source, target) {
				return errors.New("choose a report file separate from your profile")
			}
		}
		if data, err := vpnprofile.Read(*file); err == nil && multipath.IsV2(data) {
			p, err := multipath.Parse(data)
			if err != nil {
				return err
			}
			report, err := multipath.TestAll(bale.WithFile(ctx, grant), p)
			if err != nil {
				return err
			}
			return writeTests(*dest, report)
		}
		if cfg, err := vpnprofile.LoadCOLT(*file); err == nil {
			return writeTests(*dest, methodtest.VPN(ctx, cfg))
		}
	}
	p, err := profile.LoadClient(*file)
	if err != nil {
		if action == "test-all-methods" {
			report := methodtest.NewReport()
			report.Add(methodtest.Result{Method: "Profile", Outcome: "failed",
				Detail: "Could not read a valid .colt profile. Check the file, permissions, keys and endpoint."})
			return writeTests(*dest, report)
		}
		return err
	}
	logBytes, err := evidence.LogBytes(*logMax)
	if err != nil {
		return err
	}
	c, err := transfer.NewClientWithSettings(p, *state, transfer.ClientSettings{LogMaxBytes: logBytes})
	if err != nil {
		return err
	}
	defer c.Close()
	if action == "test-all-methods" {
		results, err := c.TestAllMethods(ctx, *name)
		if err != nil {
			return err
		}
		return writeTests(*dest, results)
	}
	if action == "check" {
		result, err := c.Check(ctx, *name)
		if err != nil {
			return err
		}
		return command.Output(*dest, result)
	}
	if *deadline < 0 {
		return errors.New("deadline cannot be negative")
	}
	if *deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *deadline)
		defer cancel()
	}
	result, err := c.Run(ctx, transfer.Spec{Experiment: *name, ID: *id, Direction: *direction, Condition: *condition, Size: *size},
		transfer.Options{Paths: command.CSV(*paths), RequestLimit: *timeout, Retry: *retry, Pace: *pace})
	if err != nil {
		return err
	}
	return command.Output(*dest, result)
}

func writeTests(dest string, tests methodtest.Report) error {
	if err := command.Output(dest, tests); err != nil {
		return err
	}
	if tests.Failed > 0 {
		return fmt.Errorf("%d method checks failed", tests.Failed)
	}
	return nil
}

func report(args []string) error {
	flags := command.Flags("colt-client report")
	name := flags.String("experiment", "demo", "local experiment label to read")
	dest := flags.String("output", "", "write the shareable diagnostic JSON")
	planFile := flags.String("plan", "", "optional planned trial manifest")
	windowFile := flags.String("restoration", "", "optional measured restoration window")
	var paths command.StringList
	flags.Var(&paths, "log", "event directory or exported journal, repeat for each source")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	var plan *experiment.Plan
	if *planFile != "" {
		f, err := os.Open(*planFile)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
			return errors.New("expected a regular trial plan under 64 MiB")
		}
		plan = new(experiment.Plan)
		if err := disk.Decode(f, plan); err != nil {
			return err
		}
	}
	var restoration *evidence.Restoration
	if *windowFile != "" {
		restoration = new(evidence.Restoration)
		if err := disk.ReadJSON(*windowFile, restoration); err != nil {
			return err
		}
	}
	result, err := evidence.BuildReport(*name, paths, plan, restoration)
	if err != nil {
		return err
	}
	return command.Output(*dest, result)
}

func matrix(args []string) error {
	flags := command.Flags("colt-client matrix")
	name := flags.String("experiment", "matrix", "experiment label")
	conditions := flags.String("conditions", "path-loss", "comma-separated experiment conditions")
	clients := flags.String("clients", "", "comma-separated client labels, default client-1")
	trials := flags.Int("trials", 5, "repetitions per client and case")
	dest := flags.String("output", "", "write the trial plan JSON")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	list := command.CSV(*clients)
	if len(list) == 0 {
		list = []string{command.DefaultClient}
	}
	p, err := experiment.Build(*name, list, command.CSV(*conditions), *trials)
	if err != nil {
		return err
	}
	return command.Output(*dest, p)
}

// enhanceProfile never modifies the enrollment or the original .colt.
// Existing apps can continue to use their original profiles.
func enhanceProfile(args []string) error {
	flags := command.Flags("colt-client enhance")
	source := flags.String("profile", "", "existing private v2 profile")
	config := flags.String("ech", "", "trusted public output of colt-server vpn enable-ech")
	socks := flags.Bool("local-socks", false, "include optional TCP paths through a trusted SOCKS5 companion on 127.0.0.1:9050")
	out := flags.String("output", "", "new .colt file")
	if err := command.Parse(flags, args); err != nil {
		return err
	}
	if filepath.Ext(*out) != ".colt" || (*config == "" && !*socks) {
		return errors.New("pass a new --output .colt file and --ech or --local-socks")
	}
	data, err := vpnprofile.Read(*source)
	if err != nil {
		return errors.New("could not read source profile")
	}
	p, err := multipath.Parse(data)
	if err != nil {
		return err
	}
	var public []byte
	if *config != "" {
		public, err = vpnprofile.Read(*config)
		if err != nil || len(public) == 0 {
			return errors.New("could not read gateway ECH settings")
		}
	}
	p, err = p.Enhance(public, *socks)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("use a new writable output file")
	}
	if err = errors.Join(json.NewEncoder(f).Encode(p), f.Sync(), f.Close()); err != nil {
		os.Remove(*out)
		return errors.New("could not save the new profile")
	}
	fmt.Printf("Saved %d paths over %d listeners. Keep the original file for previous versions.\n", len(p.Paths()), len(p.Routes))
	return nil
}
