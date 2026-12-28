package mimik8s

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

const (
	exitValid   = 0
	exitInvalid = 1
	exitUsage   = 2 // invalid flags, or a directory that cannot be read
)

func validate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mimik8s validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("manifests", "", "directory holding the manifests (required)")
	output := fs.String("o", "text", "output `format`: text or json")
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		return exitValid
	} else if err != nil {
		return exitUsage
	}

	var usage string
	switch {
	case fs.NArg() > 0:
		usage = fmt.Sprintf("unexpected arguments: %v", fs.Args())
	case *dir == "":
		usage = "--manifests is required"
	case *output != "text" && *output != "json":
		usage = fmt.Sprintf("unknown output format %q: use text or json", *output)
	}
	if usage != "" {
		_, _ = fmt.Fprintln(stderr, usage)
		fs.Usage()
		return exitUsage
	}

	report, err := manifests.Validate(*dir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if *output == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		err = enc.Encode(report)
	} else {
		err = printReport(stdout, report)
	}
	switch {
	case err != nil:
		_, _ = fmt.Fprintln(stderr, err)
		return exitUsage
	case !report.Valid:
		return exitInvalid
	}
	return exitValid
}

func printReport(w io.Writer, r *manifests.Report) error {
	list := func(severity string, issues []config.Issue) error {
		for _, issue := range issues {
			hint := issue.Hint
			issue.Hint = ""
			if _, err := fmt.Fprintf(w, "%s: %s\n", severity, issue); err != nil {
				return err
			}
			if hint != "" {
				if _, err := fmt.Fprintf(w, "  hint: %s\n", hint); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := errors.Join(list("error", r.Errors), list("warning", r.Warnings)); err != nil {
		return err
	}
	result := "valid"
	if !r.Valid {
		result = "invalid"
	}
	_, err := fmt.Fprintf(w, "%s, %s (errors: %d, warnings: %d)\n", result, r.Hash, len(r.Errors), len(r.Warnings))
	return err
}
