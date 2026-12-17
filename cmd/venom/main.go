package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/shakefu/venom/gen"
	"github.com/spf13/cobra"
)

// version is stamped at link time by release builds with
// -ldflags "-X main.version=<ver>"; it is empty otherwise.
var version string

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the venom CLI with the given arguments and output streams and
// returns the process exit code, implementing cli@VenomCli: an error is
// printed exactly once, here, and maps to exit code 1.
func run(args []string, stdout, stderr io.Writer) int {
	info, ok := debug.ReadBuildInfo()
	root := newRootCmd(resolveVersion(version, info, ok))
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// resolveVersion selects the version the CLI reports, implementing
// cli@CliVersionResolution: the link-time stamp when nonempty, then the main
// module version from build information when nonempty and not "(devel)",
// then "dev". ok is false when debug.ReadBuildInfo reported no build
// information, in which case info is ignored.
func resolveVersion(stamped string, info *debug.BuildInfo, ok bool) string {
	if stamped != "" {
		return stamped
	}
	if ok && info != nil {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "dev"
}

// newRootCmd builds the root command and its generate subcommand,
// implementing cli@VenomCli::INPUT and cli@GenerateCommand. ver becomes the
// root's Version, so cobra serves --version (cli@VenomCli::SIDE-EFFECT).
func newRootCmd(ver string) *cobra.Command {
	root := &cobra.Command{
		Use:     "venom",
		Short:   "Venom CLI code generator",
		Version: ver,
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
