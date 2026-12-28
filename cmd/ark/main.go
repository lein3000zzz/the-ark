// Command ark is The Ark's API server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/lein3000zzz/the-ark/internal/adapters/pluginhost"
	"github.com/lein3000zzz/the-ark/internal/buildinfo"
)

const usage = `Usage: ark [command]

Commands:
  serve     run the API server (default)
  auth      let a locked-out admin back in: ark auth help
  openapi   write the OpenAPI document: ark openapi [-out api/openapi.json]
  version   print the version
`

var errUsage = errors.New("bad usage")

func main() {
	// An external plugin begins as this program, and turns into the plugin once it is locked in.
	if pluginhost.IsLauncher() {
		os.Exit(pluginhost.Launch())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)

	stop()

	switch {
	case err == nil:
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "ark:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}

	switch command {
	case "serve":
		if err := parseFlags(flag.NewFlagSet(command, flag.ContinueOnError), args, stderr); err != nil {
			return err
		}

		return serve(ctx)
	case "auth":
		return runAuth(ctx, args, stdin, stdout, stderr)
	case "openapi":
		return writeSpec(args, stdout, stderr)
	case "version":
		_, err := fmt.Fprintln(stdout, buildinfo.Get())

		return err
	case "help", "-h", "--help":
		_, err := fmt.Fprint(stdout, usage)

		return err
	default:
		_, _ = fmt.Fprintf(stderr, "ark: unknown command %q\n\n%s", command, usage)

		return errUsage
	}
}

// parseFlags reads the flags of a command that takes no other arguments. The flag set
// prints what is wrong itself.
func parseFlags(flags *flag.FlagSet, args []string, stderr io.Writer) error {
	flags.SetOutput(stderr)

	if err := flags.Parse(args); err != nil {
		return errUsage
	}

	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "ark %s: unexpected argument %q\n", flags.Name(), flags.Arg(0))

		return errUsage
	}

	return nil
}
