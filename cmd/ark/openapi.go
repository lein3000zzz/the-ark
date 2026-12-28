package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/lein3000zzz/the-ark/internal/adapters/httpapi"
)

const (
	defaultSpecPath = "api/openapi.json"
	specPermission  = 0o644
)

func writeSpec(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("openapi", flag.ContinueOnError)
	out := flags.String("out", defaultSpecPath, "file to write, or - for standard output")

	if err := parseFlags(flags, args, stderr); err != nil {
		return err
	}

	spec, err := httpapi.Spec()
	if err != nil {
		return err
	}

	if *out == "-" {
		_, err := stdout.Write(spec)

		return err
	}

	if err := os.WriteFile(*out, spec, specPermission); err != nil {
		return fmt.Errorf("write OpenAPI document: %w", err)
	}

	return nil
}
