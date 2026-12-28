package command

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"colt/internal/disk"
)

const Version = "0.1.0"

func Flags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ContinueOnError) }

func Parse(f *flag.FlagSet, args []string) error {
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	return nil
}

func Output(path string, value any) error {
	if path != "" && path != "-" {
		return disk.WriteJSON(path, value)
	}
	output := json.NewEncoder(os.Stdout)
	output.SetIndent("", "  ")
	return output.Encode(value)
}

func CSV(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}

func DefaultClients() []string {
	names := make([]string, 0, 9)
	for _, provider := range []string{"a", "b", "c"} {
		for _, region := range []string{"north", "central", "south"} {
			names = append(names, "client-"+provider+"-"+region)
		}
	}
	return names
}

type StringList []string

func (s *StringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}
func (s *StringList) String() string { return fmt.Sprint([]string(*s)) }

func MainError(err error) {
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
