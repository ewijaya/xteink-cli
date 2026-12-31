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

func newTasksCmd(app *App) *cobra.Command {
	var (
		status   string
		taskType string
		page     int
		limit    int
	)

	cmd := &cobra.Command{
		Use:     "tasks",
		Aliases: []string{"task"},
		Short:   "Inspect, watch, or cancel XT-Cloud device delivery tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTasksList(cmd.Context(), app, status, taskType, page, limit)
		},
	}

	cmd.Flags().StringVar(&status, "status", "", "Filter by status (pending, processing, done, failed, cancelled, retry)")
	cmd.Flags().StringVar(&taskType, "type", "", "Filter by type (download, ebook_convert, url_plain_text)")
	cmd.Flags().IntVar(&page, "page", 1, "Page number")
	cmd.Flags().IntVar(&limit, "limit", 20, "Items per page")

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List cloud delivery tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTasksList(cmd.Context(), app, status, taskType, page, limit)
		},
	}
	lsCmd.Flags().StringVar(&status, "status", "", "Filter by status")
	lsCmd.Flags().StringVar(&taskType, "type", "", "Filter by task type")
	lsCmd.Flags().IntVar(&page, "page", 1, "Page number")
	lsCmd.Flags().IntVar(&limit, "limit", 20, "Items per page")

	rmCmd := &cobra.Command{
		Use:     "rm <task-id>...",
		Aliases: []string{"cancel", "delete"},
		Short:   "Cancel or delete one or more cloud tasks",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, app.Device)
			if err != nil {
				return err
			}
			var removed []string
			for _, id := range args {
				if err := app.withAutoRelogin(ctx, client, creds, func() error {
					return client.DeleteTask(ctx, id, dev)
				}); err != nil {
					return mapError(err)
				}
				removed = append(removed, id)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"cancelled": removed,
					"device_id": dev.CanonicalID(),
				})
			}
			for _, id := range removed {
				fmt.Fprintf(app.Stdout, "Cancelled task %s\n", id)
			}
			return nil
		},
	}

	var (
		watchID       string
		watchInterval time.Duration
		watchTimeout  time.Duration
	)
	watchCmd := &cobra.Command{
		Use:   "watch",
		Short: "Poll cloud tasks until active tasks (or a specific --id) finish",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), watchTimeout+10*time.Second)
			defer cancel()

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, app.Device)
			if err != nil {
				return err
			}

			if watchID != "" {
				task, wErr := waitForTask(ctx, client, dev, watchID, watchInterval, watchTimeout)
				if wErr != nil {
					return mapError(wErr)
				}
				if app.JSON {
					return output.WriteJSON(app.Stdout, task)
				}
				fmt.Fprintf(app.Stdout, "Task %s -> %s (%s)\n", task.EffectiveID(), task.Status, task.SavePath)
				return nil
			}

			deadline := time.Now().Add(watchTimeout)
			for {
				var resp *api.TaskListResponse
				if err := app.withAutoRelogin(ctx, client, creds, func() error {
					var lErr error
					resp, lErr = client.ListTasks(ctx, api.TaskListOptions{Device: dev, Page: 1, PageSize: 20})
					return lErr
				}); err != nil {
					return mapError(err)
				}
				if resp.TotalPending == 0 && resp.TotalProcessing == 0 {
					if app.JSON {
						return output.WriteJSON(app.Stdout, resp)
					}
					fmt.Fprintf(app.Stdout, "No pending or processing tasks on %s (total=%d, done=%d).\n",
						dev.DisplayName(), resp.Total, resp.TotalDone)
					return nil
				}
				if !app.JSON {
					fmt.Fprintf(app.Stderr, "Waiting on %s: pending=%d processing=%d done=%d...\n",
						dev.DisplayName(), resp.TotalPending, resp.TotalProcessing, resp.TotalDone)
				}
				if time.Now().After(deadline) {
					return output.NewError(output.ExitError, "watch_timeout", "timed out waiting for cloud tasks to finish", nil)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(watchInterval):
				}
			}
		},
	}
	watchCmd.Flags().StringVar(&watchID, "id", "", "Specific task ID to watch")
	watchCmd.Flags().DurationVar(&watchInterval, "interval", 3*time.Second, "Polling interval")
	watchCmd.Flags().DurationVar(&watchTimeout, "timeout", 5*time.Minute, "Maximum time to wait")

	cmd.AddCommand(lsCmd, rmCmd, watchCmd)
	return cmd
}

func runTasksList(parentCtx context.Context, app *App, status, taskType string, page, limit int) error {
	ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
	defer cancel()

	// Scoped relay mode (read-only task delivery status for pinned reader).
	relayClient, rErr := app.loadRelayClient()
	if rErr != nil {
		return rErr
	}
	if relayClient != nil {
		resp, err := relayClient.ListTasks(ctx, status, taskType)
		if err != nil {
			return mapError(err)
		}
		if app.JSON {
			return output.WriteJSON(app.Stdout, resp)
		}
		if len(resp.Tasks) == 0 {
			fmt.Fprintf(app.Stdout, "No tasks found for %s.\n", resp.DeviceID)
			return nil
		}
		tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "TASK_ID\tSTATUS\tTYPE\tSAVE_PATH\tCREATED")
		for _, t := range resp.Tasks {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				t.TaskID, t.Status, t.TaskType, t.SavePath, formatTimeShort(t.CreatedAt))
		}
		return tw.Flush()
	}

	cfg, creds, client, _, err := app.loadConfigAndClient(true)
	if err != nil {
		return err
	}
	dev, err := app.resolveDevice(ctx, cfg, creds, client, app.Device)
	if err != nil {
		return err
	}
	var resp *api.TaskListResponse
	if err := app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		resp, lErr = client.ListTasks(ctx, api.TaskListOptions{
			Device:   dev,
			Status:   status,
			TaskType: taskType,
			Page:     page,
			PageSize: limit,
		})
		return lErr
	}); err != nil {
		return mapError(err)
	}

	if app.JSON {
		return output.WriteJSON(app.Stdout, map[string]any{
			"device_id":        dev.CanonicalID(),
			"device_name":      dev.DisplayName(),
			"total":            resp.Total,
			"total_pending":    resp.TotalPending,
			"total_processing": resp.TotalProcessing,
			"total_done":       resp.TotalDone,
			"tasks":            resp.Tasks,
		})
	}
	if len(resp.Tasks) == 0 {
		fmt.Fprintf(app.Stdout, "No tasks found for %s (%s).\n", dev.DisplayName(), dev.CanonicalID())
		return nil
	}
	tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "TASK_ID\tSTATUS\tTYPE\tSAVE_PATH\tCREATED")
	for _, t := range resp.Tasks {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			t.EffectiveID(), t.Status, t.TaskType, t.SavePath, formatTimeShort(t.CreatedAt))
	}
	return tw.Flush()
}

func waitForTask(ctx context.Context, client *api.Client, dev *api.Device, taskID string, interval, timeout time.Duration) (*api.Task, error) {
	if interval <= 0 {
		interval = 3 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		resp, err := client.ListTasks(ctx, api.TaskListOptions{Device: dev, Page: 1, PageSize: 50})
		if err != nil {
			return nil, err
		}
		for i := range resp.Tasks {
			t := &resp.Tasks[i]
			if t.EffectiveID() == taskID {
				if t.IsTerminal() {
					return t, nil
				}
				break
			}
		}
		if time.Now().After(deadline) {
			return nil, output.NewError(output.ExitError, "wait_timeout", fmt.Sprintf("timed out waiting for task %s", taskID), nil)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}
