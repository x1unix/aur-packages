package aur

import (
	"context"
	"errors"
	"flag"
	"fmt"
)

// Run dispatches an update or publish command from the repository root.
func Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: aur-packages update | publish [--packages NAMES | --before SHA --after SHA] [--dry-run]")
	}
	switch args[0] {
	case "update":
		if len(args) != 1 {
			return errors.New("update takes no arguments")
		}
		return update(ctx)
	case "publish":
		flags := flag.NewFlagSet("publish", flag.ContinueOnError)
		names := flags.String("packages", "", "package basenames separated by commas or whitespace")
		before := flags.String("before", "", "previous main commit")
		after := flags.String("after", "", "main commit from the push event")
		dryRun := flags.Bool("dry-run", false, "print matching packages without contacting AUR")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("unexpected positional arguments")
		}
		return publish(ctx, *names, *before, *after, *dryRun)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
