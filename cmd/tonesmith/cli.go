package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/internal/config"
)

// Exit codes shared by every subcommand.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

// defaultCommand runs when no subcommand is given.
const defaultCommand = "serve"

// exitError is an error of a command that has its own exit code and needs no usage text. Every other error that a
// command returns is a mistake in the command line, and run answers it with the usage and exit code 2.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

// usageFailure is the exit code 2 for a problem with the configuration, which the usage would not help to fix.
func usageFailure(err error) error { return &exitError{code: exitUsage, err: err} }

// runtimeFailure is the exit code 1 for a command that was started correctly and failed.
func runtimeFailure(err error) error { return &exitError{code: exitFailure, err: err} }

// newRootCommand declares the command tree. New subcommands are added here. info is the build that the version endpoint
// and command report; assets is the built web app (web.Dist in production); dotenv is the .env file whose settings are
// added to the environment of the process (".env" in production, "" for none).
//
// Before a command that needs settings runs, the root loads the file and the configuration, once, and hands the
// configuration to the command. It does so after the command line is parsed and checked, so help, a usage error and the
// commands that need no settings read neither. If the file or the configuration is invalid, the error holds the
// problems and the exit code 2.
//
// The root has nothing to run: run supplies the default command when there are no arguments. Errors and usage are
// left to run, so that the exit code and the output are the same for every command.
func newRootCommand(info buildinfo.Info, assets fs.FS, dotenv string) *cobra.Command {
	cfg := new(config.Config)

	root := &cobra.Command{
		Use:   "tonesmith",
		Short: "ToneSmith, a self-hosted toolbox for guitar players",
		Long: "ToneSmith is a self-hosted toolbox for guitar players.\n\n" +
			"Without a command it runs " + defaultCommand + ".",
		SilenceErrors: true,
		SilenceUsage:  true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if _, needed := cmd.Annotations[needsSettings]; !needed {
				return nil
			}

			if err := loadDotenv(dotenv); err != nil {
				return usageFailure(err)
			}

			loaded, err := config.Load()
			if err != nil {
				return usageFailure(err)
			}

			*cfg = loaded

			return nil
		},
	}

	root.SetHelpCommand(newHelpCommand())
	root.AddCommand(
		newAdminCommand(cfg),
		newHealthcheckCommand(cfg),
		newMigrateCommand(cfg),
		newServeCommand(cfg, info, assets),
		newVersionCommand(info),
	)

	return root
}

// newHelpCommand returns the help command. The library's own answers an unknown topic with exit code 0 and its text
// on stdout, and its lookup ignores words after a command that takes no subcommands. This one treats every word
// that does not name a command, at any level, as an unknown command: exit code 2 and the usage on stderr.
func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long: "Help provides help for any command in the application.\n" +
			"Type tonesmith help [path to command] for details.",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Find also returns an error for an unknown word at the top; the words left over cover every level.
			target, rest, _ := cmd.Root().Find(args)
			if len(rest) > 0 {
				return fmt.Errorf("unknown help topic %q", rest[0])
			}

			// The help flag is added when a command runs, which this one does not.
			target.InitDefaultHelpFlag()

			return target.Help()
		},
	}
}

// run executes the command line args with root and returns the process exit code. No arguments select the default
// command. Help goes to stdout. An error goes to stderr as "<command>: <message>"; the usage follows when the
// command line was wrong, and the exit code is 2 then, as for a configuration error, and 1 for a command that failed.
func run(ctx context.Context, root *cobra.Command, args []string, stdout, stderr io.Writer) int {
	// Also keeps the library from reading os.Args when there are none.
	if len(args) == 0 {
		args = []string{defaultCommand}
	}

	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return exitOK
	}

	fmt.Fprintf(stderr, "%s: %v\n", cmd.CommandPath(), err)

	if exit, ok := errors.AsType[*exitError](err); ok {
		return exit.code
	}

	fmt.Fprintf(stderr, "\n%s", cmd.UsageString())

	return exitUsage
}
