// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
)

// parseDemoArgs parses into flags the arguments in line, separated by
// spaces, for a system that starts the client without a command line
// (demoArgs). Only the flags of the demo are taken, and -profile-capture after
// -demo: the rest reach the user's accounts and files.
func parseDemoArgs(flags *flag.FlagSet, line string) error {
	args := strings.Fields(line)
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") && !(arg == "-profile-capture" && args[0] == "-demo") && !strings.HasPrefix(strings.TrimPrefix(arg, "-"), "demo") {
			return fmt.Errorf("%s is not a flag of the demo", arg)
		}
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return errors.New("the arguments start with a flag, as -demo")
	}
	return flags.Parse(args)
}
