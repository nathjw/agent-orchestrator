package cli

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/spf13/cobra"
)

// remoteHostStatus mirrors the small part of the loopback mobile status API
// needed to pair another client with a headless daemon.
type remoteHostStatus struct {
	Enabled                  bool       `json:"enabled"`
	LoopbackOnly             bool       `json:"loopbackOnly"`
	Port                     int        `json:"port"`
	HostID                   string     `json:"hostId"`
	Password                 string     `json:"password"`
	RequireDeviceCredentials bool       `json:"requireDeviceCredentials"`
	PasswordLastUsedAt       *time.Time `json:"passwordLastUsedAt"`
	Endpoints                []struct {
		Kind   string `json:"kind"`
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Secure bool   `json:"secure"`
	} `json:"endpoints"`
}

func newRemoteHostCommand(ctx *commandContext) *cobra.Command {
	root := &cobra.Command{Use: "remote-host", Short: "Manage this machine's remote listener"}
	var loopbackOnly, showPassword bool
	for _, action := range []struct {
		name, method, path string
	}{
		{"status", "GET", "mobile/status"},
		{"enable", "POST", "mobile/enable-lan-only"},
		{"disable", "POST", "mobile/disable"},
	} {
		cmd := &cobra.Command{
			Use: action.name, Args: noArgs,
			Short: action.name + " this machine's authenticated remote listener",
			RunE: func(cmd *cobra.Command, _ []string) error {
				var status remoteHostStatus
				method, path := action.method, action.path
				if action.name == "enable" && loopbackOnly {
					method, path = "POST", "mobile/enable-loopback-only"
				}
				err := ctx.doJSON(cmd.Context(), method, path, nil, &status)
				if err != nil {
					return remoteHostDaemonError(err)
				}
				if !status.Enabled {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "Remote host disabled")
					return err
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Remote host enabled\nHost ID: %s\n", status.HostID); err != nil {
					return err
				}
				if status.LoopbackOnly && status.Port > 0 {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Address: http://127.0.0.1:%d\n", status.Port); err != nil {
						return err
					}
				}
				for _, endpoint := range status.Endpoints {
					scheme := "http"
					if endpoint.Secure {
						scheme = "https"
					}
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Address: %s://%s\n", scheme, net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))); err != nil {
						return err
					}
				}
				if status.RequireDeviceCredentials {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "The pairing password is off. Run `ao remote-host pair` for a code to pair a device.")
					return err
				}
				if action.name == "enable" {
					// Only a daemon without pairing codes prints the password.
					var pairing remoteHostPairingCode
					err := ctx.doJSON(cmd.Context(), http.MethodPost, "mobile/pairing-code", nil, &pairing)
					var apiErr apiResponseError
					unsupported := errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusNotImplemented)
					switch {
					case unsupported:
					case err != nil:
						return remoteHostDaemonError(err)
					case pairing.Code == "":
						return errors.New("the daemon returned an empty pairing code; run `ao remote-host pair`")
					default:
						return printPairingCode(cmd, pairing)
					}
				}
				if status.Password != "" && action.name == "status" && !showPassword {
					if status.PasswordLastUsedAt != nil {
						if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Pairing password last used: %s\n", status.PasswordLastUsedAt.Local().Format("2006-01-02 15:04")); err != nil {
							return err
						}
					}
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "Pairing password hidden; run `ao remote-host status --show-password` to show it, or `ao remote-host pair` for a one-time code.")
					return err
				}
				if status.Password != "" {
					_, err := fmt.Fprintf(cmd.OutOrStdout(), "Password: %s\n", status.Password)
					return err
				}
				return nil
			},
		}
		if action.name == "enable" {
			cmd.Flags().BoolVar(&loopbackOnly, "loopback-only", false, "Accept authenticated host connections only from this machine, without a tunnel")
		}
		if action.name == "status" {
			cmd.Flags().BoolVar(&showPassword, "show-password", false, "Print the pairing password")
		}
		root.AddCommand(cmd)
	}
	root.AddCommand(newRemoteHostPairCommand(ctx))
	root.AddCommand(newRemoteHostDevicesCommand(ctx))
	root.AddCommand(newRemoteHostRequireDeviceCredentialsCommand(ctx))
	return root
}

func remoteHostDaemonError(err error) error {
	if errors.Is(err, errDaemonNotRunning) {
		return daemonUnavailableError{message: "Orchestrator daemon is not running — run `ao daemon` on this machine", cause: errDaemonNotRunning}
	}
	return err
}
