package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

type heapProfileStatus struct {
	State    string `json:"state"`
	Source   string `json:"source,omitempty"`
	Interval string `json:"interval,omitempty"`
	Samples  int    `json:"samples"`
	Latest   string `json:"latest,omitempty"`
}

func newHeapProfileCommand(ctx *commandContext) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:       "heap-profile <start|status|stop>",
		Short:     "Manage a short Go heap capture on the daemon host",
		Long:      "Start writes a private baseline immediately and five more heap profiles one minute apart. Each capture forces garbage collection. Status reports progress. Stop cancels future CLI captures and keeps existing files.",
		Args:      exactArgs(1),
		ValidArgs: []string{"start", "status", "stop"},
		RunE: func(cmd *cobra.Command, args []string) error {
			const path = "dev/heap-profile"
			var out heapProfileStatus
			var err error
			switch args[0] {
			case "start":
				err = ctx.postJSON(cmd.Context(), path, nil, &out)
			case "status":
				err = ctx.getJSON(cmd.Context(), path, &out)
			case "stop":
				err = ctx.deleteJSON(cmd.Context(), path, &out)
			default:
				return usageError{fmt.Errorf("expected heap-profile start, status or stop")}
			}
			if err != nil {
				return err
			}
			if jsonOutput {
				return writeJSON(cmd.OutOrStdout(), out)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Heap profiling %s", out.State)
			if out.Source != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " (%s, interval %s, samples %d)", out.Source, out.Interval, out.Samples)
			}
			if out.Latest != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\nLatest file $AO_DATA_DIR/heap-profiles/%s", out.Latest)
			}
			if out.State == "failed" {
				fmt.Fprint(cmd.OutOrStdout(), "\nCheck the daemon log for the write error.")
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout())
			return err
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print capture status as JSON")
	return cmd
}
