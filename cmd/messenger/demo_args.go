// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"runtime"
	"slices"
	"strings"
)

// parseDemoArgs parses into flags the arguments in line, separated by
// spaces, for a system that starts the client without a command line
// (demoArgs). Only the flags of the demo are taken, and -profile-capture after
// -demo: the rest reach the user's accounts and files.
//
// A wrong argument is an error and never ends the process (wrongDemoArg).
// The arguments before it hold, unless one is not for the demo at all, and
// -demo holds wherever it stands: who asked for the demo is not shown the
// accounts.
func parseDemoArgs(flags *flag.FlagSet, line string) error {
	args := strings.Fields(line)
	err := checkDemoArgs(args)
	if err == nil {
		handling, output := flags.ErrorHandling(), flags.Output()
		flags.Init(flags.Name(), flag.ContinueOnError)
		// The error tells enough, without the list of all the flags.
		flags.SetOutput(io.Discard)
		err = flags.Parse(args)
		flags.Init(flags.Name(), handling)
		flags.SetOutput(output)
	}
	if err != nil && slices.Contains(args, "-demo") {
		return errors.Join(err, flags.Set("demo", "true"))
	}
	return err
}

// checkDemoArgs refuses the arguments that are not the demo's.
func checkDemoArgs(args []string) error {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") && !(arg == "-profile-capture" && args[0] == "-demo") && !strings.HasPrefix(strings.TrimPrefix(arg, "-"), "demo") {
			return fmt.Errorf("%s is not a flag of the demo", arg)
		}
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return errors.New("the arguments start with a flag, as -demo")
	}
	return nil
}

// wrongDemoArg tells of a demo's flag whose value cannot be used, by end,
// which ends the process. Android starts an app that ended on the screen
// again, at once and without end, and shows nothing but its icon: there the
// demo goes on without the flag, with a line in the log.
func wrongDemoArg(end func(v ...any), name string, err error) {
	if runtime.GOOS == "android" {
		log.Printf("%s is left out: %v", name, err)
		return
	}
	end(name, ": ", err)
}
