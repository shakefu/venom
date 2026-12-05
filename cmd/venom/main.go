package main

import (
	"fmt"
	"io"
	"os"

	"github.com/shakefu/venom/gen"
	"github.com/spf13/cobra"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the venom CLI with the given arguments and output streams and
// returns the process exit code, implementing cli@VenomCli: an error is
// printed exactly once, here, and maps to exit code 1.
func run(args []string, stdout, stderr io.Writer) int {
	root := newRootCmd()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// newRootCmd builds the root command and its generate subcommand,
// implementing cli@VenomCli::INPUT and cli@GenerateCommand.
func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "venom",
		Short: "Venom CLI code generator",
		// run prints the error itself; without these cobra would print it a
		// second time and append the usage block (cli@VenomCli::ERROR).
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	generate := &cobra.Command{
		Use:   "generate [dir]",
		Short: "Generate venom registration code for a package",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			// Skipped-call warnings go to standard error (cli@GenerateCommand).
			return gen.GenerateWithWarnings(dir, cmd.ErrOrStderr())
		},
	}

	root.AddCommand(generate)
	return root
}
