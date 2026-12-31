package cli

import (
	"context"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/spf13/cobra"
)

func newDevicesCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "devices",
		Aliases: []string{"device"},
		Short:   "List bound XTEINK devices and choose a default device",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDevicesList(cmd.Context(), app)
		},
	}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List bound XTEINK devices",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDevicesList(cmd.Context(), app)
		},
	}

	useCmd := &cobra.Command{
		Use:   "use <device-id|name|alias>",
		Short: "Set the default target device",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
			defer cancel()

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, args[0])
			if err != nil {
				return err
			}
			cfg.DefaultDevice = dev.CanonicalID()
			if err := cfg.Save(); err != nil {
				return output.NewError(output.ExitError, "config_save_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"default_device": dev.CanonicalID(),
					"device":         dev,
				})
			}
			fmt.Fprintf(app.Stdout, "Default device set to %s (%s)\n", dev.DisplayName(), dev.CanonicalID())
			return nil
		},
	}

	aliasCmd := &cobra.Command{
		Use:   "alias <alias> <device-id|name>",
		Short: "Assign a short local alias to a device",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
			defer cancel()

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, args[1])
			if err != nil {
				return err
			}
			if cfg.DeviceAliases == nil {
				cfg.DeviceAliases = map[string]string{}
			}
			cfg.DeviceAliases[args[0]] = dev.CanonicalID()
			if err := cfg.Save(); err != nil {
				return output.NewError(output.ExitError, "config_save_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"alias":     args[0],
					"device_id": dev.CanonicalID(),
					"device":    dev,
				})
			}
			fmt.Fprintf(app.Stdout, "Aliased %q -> %s (%s)\n", args[0], dev.DisplayName(), dev.CanonicalID())
			return nil
		},
	}

	cmd.AddCommand(lsCmd, useCmd, aliasCmd)
	return cmd
}

func runDevicesList(parentCtx context.Context, app *App) error {
	ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
	defer cancel()

	cfg, creds, client, _, err := app.loadConfigAndClient(true)
	if err != nil {
		return err
	}
	var devices []api.Device
	if err := app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		devices, lErr = client.ListDevices(ctx)
		return lErr
	}); err != nil {
		return mapError(err)
	}

	if app.JSON {
		return output.WriteJSON(app.Stdout, map[string]any{
			"default_device": cfg.DefaultDevice,
			"aliases":        cfg.DeviceAliases,
			"devices":        devices,
		})
	}
	if len(devices) == 0 {
		fmt.Fprintln(app.Stdout, "No XTEINK devices bound to this account.")
		return nil
	}

	tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "DEFAULT\tNAME\tDEVICE_ID\tTYPE\tSCREEN\tFIRMWARE")
	for _, d := range devices {
		mark := ""
		if cfg.DefaultDevice == d.CanonicalID() || (cfg.DefaultDevice == "" && len(devices) == 1) {
			mark = "*"
		}
		screen := "-"
		if d.ScreenWidth > 0 && d.ScreenHeight > 0 {
			screen = fmt.Sprintf("%dx%d", d.ScreenWidth, d.ScreenHeight)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			mark, d.DisplayName(), d.CanonicalID(), d.DeviceType, screen, d.Version)
	}
	return tw.Flush()
}
