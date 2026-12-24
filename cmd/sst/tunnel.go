package main

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/sst/sst/v3/cmd/sst/cli"
	"github.com/sst/sst/v3/cmd/sst/mosaic/dev"
	"github.com/sst/sst/v3/cmd/sst/mosaic/ui"
	"github.com/sst/sst/v3/internal/util"
	"github.com/sst/sst/v3/pkg/process"
	"github.com/sst/sst/v3/pkg/project"
	"github.com/sst/sst/v3/pkg/server"
	"github.com/sst/sst/v3/pkg/tunnel"
)

var CmdTunnel = &cli.Command{
	Name: "tunnel",
	Description: cli.Description{
		Short: "Start a tunnel",
		Long: strings.Join([]string{
			"Start a tunnel.",
			"",
			"```bash frame=\"none\"",
			"sst tunnel",
			"```",
			"",
			"If your app has a VPC with `bastion` enabled, you can use this to connect to it.",
			"This will forward traffic from the following ranges over SSH:",
			"- `10.0.4.0/22`",
			"- `10.0.12.0/22`",
			"- `10.0.0.0/22`",
			"- `10.0.8.0/22`",
			"",
			"The tunnel allows your local machine to access resources that are in the VPC.",
			"",
			":::note",
			"The tunnel is only available for apps that have a VPC with `bastion` enabled.",
			":::",
			"",
			"If you are running `sst dev`, this tunnel will be started automatically under the",
			"_Tunnel_ tab in the sidebar.",
			"",
			":::tip",
			"This is automatically started when you run `sst dev`.",
			":::",
			"",
			"You can start this manually if you want to connect to a different stage.",
			"",
			"```bash frame=\"none\"",
			"sst tunnel --stage production",
			"```",
			"",
			"This needs a network interface on your local machine. You can create this",
			"with the `sst tunnel install` command.",
		}, "\n"),
	},
	Run: func(c *cli.Cli) error {
		if tunnel.NeedsInstall() {
			return util.NewReadableError(nil, "The sst tunnel needs to be installed or upgraded. Run `sudo sst tunnel install`")
		}

		if tunnel.IsRunning() {
			return util.NewReadableError(nil, "Another tunnel process is already running. Stop it before starting a new one.")
		}

		cfgPath, err := c.Discover()
		if err != nil {
			return err
		}

		slog.Info("starting tunnel")

		var completed *project.CompleteEvent

		stage, err := c.Stage(cfgPath)
		if err != nil {
			return err
		}

		if url, err := server.Discover(cfgPath, stage); err == nil {
			completed, err = dev.Completed(c.Context, url)
			if err != nil {
				return err
			}
		} else {
			proj, err := c.InitProject()
			if err != nil {
				return err
			}
			completed, err = proj.GetCompleted(c.Context)
			if err != nil {
				return err
			}
		}

		if err != nil {
			return err
		}
		if len(completed.Tunnels) == 0 {
			return util.NewReadableError(nil, "No tunnels found for stage "+stage)
		}
		var tun project.Tunnel
		for _, item := range completed.Tunnels {
			tun = item
		}
		subnets := strings.Join(tun.Subnets, ",")
		// run as root
		tunnelCmd := process.CommandContext(
			c.Context,
			"sudo", "-n", "-E",
			tunnel.BINARY_PATH, "tunnel", "start",
			"--subnets", subnets,
			"--host", tun.IP,
			"--user", tun.Username,
			"--print-logs",
		)
		tunnelCmd.Env = append(
			os.Environ(),
			"SST_SKIP_LOCAL=true",
			"SST_SKIP_DEPENDENCY_CHECK=true",
			"SSH_PRIVATE_KEY="+tun.PrivateKey,
			"SST_LOG="+sudoLogPath(os.Getenv("SST_LOG")),
		)
		tunnelCmd.Stdout = os.Stdout
		slog.Info("starting tunnel", "cmd", tunnelCmd.Args)
		fmt.Println(ui.TEXT_HIGHLIGHT_BOLD.Render("Tunnel"))
		fmt.Println()
		fmt.Print(ui.TEXT_HIGHLIGHT_BOLD.Render("▤"))
		fmt.Println(ui.TEXT_NORMAL.Render("  " + tun.IP))
		fmt.Println()
		fmt.Print(ui.TEXT_SUCCESS_BOLD.Render("➜"))
		fmt.Println(ui.TEXT_NORMAL.Render("  Ranges"))
		for _, subnet := range tun.Subnets {
			fmt.Println(ui.TEXT_DIM.Render("   " + subnet))
		}
		fmt.Println()
		fmt.Println(ui.TEXT_DIM.Render("Waiting for connections..."))
		fmt.Println()
		stderr, _ := tunnelCmd.StderrPipe()
		tunnelCmd.Start()
		output, _ := io.ReadAll(stderr)
		if len(bytes.TrimSpace(output)) > 0 && !strings.Contains(string(output), "password is required") {
			// Surface failures from the root tunnel process (for example a
			// crash at startup) instead of silently waiting forever.
			fmt.Fprintln(os.Stderr, strings.TrimSpace(string(output)))
		}
		if strings.Contains(string(output), "password is required") {
			return util.NewReadableError(nil, "Make sure you have installed the tunnel with `sudo sst tunnel install`")
		}
		return nil
	},
	Children: []*cli.Command{
		{
			Name: "install",
			Description: cli.Description{
				Short: "Install the tunnel",
				Long: strings.Join([]string{
					"Install the tunnel.",
					"",
					"To be able to create a tunnel, SST needs to create a network interface on your local",

					"",
					"```bash \"sudo\"",
					"sudo sst tunnel install",
					"```",
					"",
					"You only need to run this once on your machine.",
				}, "\n"),
			},
			Run: func(c *cli.Cli) error {
				currentUser, err := user.Current()
				if err != nil {
					return err
				}
				if currentUser.Uid != "0" {
					return util.NewReadableError(nil, "You need to run this command as root")
				}
				err = tunnel.Install()
				if err != nil {
					return err
				}
				ui.Success("Tunnel installed successfully.")
				return nil
			},
		},
		{
			Name: "start",
			Description: cli.Description{
				Short: "Start the tunnel",
				Long: strings.Join([]string{
					"Start the tunnel.",
					"",
					"This will start the tunnel.",
					"",
					"This is required for the tunnel to work.",
				}, "\n"),
			},
			Hidden: true,
			Flags: []cli.Flag{
				{
					Name: "subnets",
					Type: "string",
					Description: cli.Description{
						Short: "The subnet to use for the tunnel",
						Long:  "The subnet to use for the tunnel",
					},
				},
				{
					Name: "host",
					Type: "string",
					Description: cli.Description{
						Short: "The host to use for the tunnel",
						Long:  "The host to use for the tunnel",
					},
				},
				{
					Name: "port",
					Type: "string",
					Description: cli.Description{
						Short: "The port to use for the tunnel",
						Long:  "The port to use for the tunnel",
					},
				},
				{
					Name: "user",
					Type: "string",
					Description: cli.Description{
						Short: "The user to use for the tunnel",
						Long:  "The user to use for the tunnel",
					},
				},
			},
			Run: func(c *cli.Cli) error {
				subnets := strings.Split(c.String("subnets"), ",")
				host := c.String("host")
				port := c.String("port")
				user := c.String("user")
				if port == "" {
					port = "22"
				}
				slog.Info("starting tunnel", "subnet", subnets, "host", host, "port", port)
				err := tunnel.Start(subnets...)
				if err != nil {
					return err
				}
				defer tunnel.Stop()
				slog.Info("tunnel started")
				err = tunnel.StartProxy(
					c.Context,
					user,
					host+":"+port,
					[]byte(os.Getenv("SSH_PRIVATE_KEY")),
				)
				if err != nil {
					slog.Error("failed to start tunnel", "error", err)
				}
				return nil
			},
		},
	},
}

// sudoLogPath returns the log file path for the root tunnel process. When the
// current process has no SST_LOG, an empty value would make the root process
// fall back to a temp file named after the current second, which collides with
// the temp log of this process. Use a unique path instead.
func sudoLogPath(current string) string {
	if current != "" {
		return strings.ReplaceAll(current, ".log", "_sudo.log")
	}
	f, err := os.CreateTemp("", "sst-*-sudo.log")
	if err != nil {
		return filepath.Join(os.TempDir(), fmt.Sprintf("sst-%d-sudo.log", os.Getpid()))
	}
	name := f.Name()
	f.Close()
	// Remove the placeholder so the root process creates the file itself.
	os.Remove(name)
	return name
}
