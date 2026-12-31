package cli

import (
	"fmt"

	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/tui"
	"github.com/spf13/cobra"
)

func newTUICmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive terminal interface for books, sending, tasks, and devices",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !isInputTTY(app.Stdin) {
				return output.NewError(output.ExitUsage, "tty_required", "xteink tui requires an interactive terminal", nil)
			}
			cfg, _, client, region, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			account := cfg.Nickname
			if account == "" {
				account = cfg.Email
			}
			if account == "" {
				account = "signed-in"
			}
			if err := tui.Run(tui.Backend{
				Client:       client,
				Config:       cfg,
				Region:       region,
				AccountLabel: account,
			}); err != nil {
				return output.NewError(output.ExitError, "tui_error", fmt.Sprintf("tui exited with error: %v", err), err)
			}
			return nil
		},
	}
}
