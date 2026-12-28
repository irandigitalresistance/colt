package command

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/irandigitalresistance/colt/internal/disk"
	"github.com/irandigitalresistance/colt/internal/evidence"
)

func Logs(action, defaultState string, args []string) error {
	flags := Flags(action + " logs")
	state := flags.String("state", defaultState, "private state directory")
	experiment := flags.String("experiment", "", "export only this experiment")
	output := flags.String("output", "", "write retained JSON events to this file")
	limit := flags.Int64("log-max-mb", 0, "change the retained event limit in decimal MB (default 50)")
	if err := Parse(flags, args); err != nil {
		return err
	}
	maximum, err := evidence.LogBytes(*limit)
	if err != nil {
		return err
	}
	if err := evidence.ConfigureLogs(*state, maximum); err != nil {
		return err
	}
	path := filepath.Join(*state, "events")
	write := func(w io.Writer) error { return evidence.ExportEvents(w, []string{path}, *experiment) }
	if *output == "" || *output == "-" {
		return write(os.Stdout)
	}
	outputDir, err := filepath.Abs(filepath.Dir(*output))
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(outputDir); err == nil {
		outputDir = resolved
	}
	logDir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	logDir, err = filepath.Abs(logDir)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(logDir, outputDir)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("choose an export file outside the rolling event directory")
	}
	return disk.AtomicFile(*output, write)
}
