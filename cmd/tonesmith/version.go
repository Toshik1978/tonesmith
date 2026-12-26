package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
)

// newVersionCommand returns the version subcommand, which prints the build metadata of the binary.
func newVersionCommand(info buildinfo.Info) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version, commit and build time",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "version: %s\ncommit: %s\nbuild time: %s\n",
				info.Version, info.Commit, info.BuildTime)

			return nil
		},
	}
}
