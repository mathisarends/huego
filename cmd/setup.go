package cmd

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/mathisarends/huego/internal/config"
	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

type setupResult struct {
	BridgeIP   string `json:"bridge_ip"`
	ConfigPath string `json:"config_path"`
}

type bridgeSelectionError struct{ bridges []hue.DiscoveredBridge }

func (e *bridgeSelectionError) Error() string {
	return fmt.Sprintf("found %d bridges; choose an address with --ip", len(e.bridges))
}

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Find a bridge and register huego with it",
	Long: "Find a bridge and register huego with it. Without --ip the bridge is looked up\n" +
		"through discovery.meethue.com; control stays local afterwards. Press the bridge's\n" +
		"link button when asked: setup waits up to 60 seconds for it.\n\n" +
		"Progress goes to stderr and the saved bridge address and path to stdout. With\n" +
		"--json, discovery with multiple bridges reports their addresses and exits. Rerun\n" +
		"with --ip to select one without prompting for input.",
	Example: "  huego setup\n  huego setup --ip 192.168.1.20 --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		path, err := config.BridgePath()
		if err != nil {
			return err
		}

		ip, _ := cmd.Flags().GetString("ip")
		if ip == "" {
			if err := writeProgress(cmd, "discovery", "Searching for bridges via discovery.meethue.com...", 0); err != nil {
				return err
			}
			bridges, err := hue.DiscoverBridges(ctx)
			if err != nil {
				return err
			}
			bridge, err := selectBridge(cmd, bridges)
			if err != nil {
				return err
			}
			ip = bridge.InternalIPAddress
		}

		if err := writeProgress(cmd, "link_button", fmt.Sprintf("Using bridge at %s. Press the link button on the bridge now (waiting up to 60 seconds)...", ip), 0); err != nil {
			return err
		}
		app, err := hue.RegisterAppKey(ctx, ip)
		if err != nil {
			return err
		}

		saved := config.Bridge{IP: ip, AppKey: app.AppKey, ClientKey: app.ClientKey}
		if err := saveBridge(path, saved); err != nil {
			return err
		}
		result := setupResult{BridgeIP: saved.IP, ConfigPath: path}
		if written, err := writeJSON(cmd, result); written || err != nil {
			return err
		}
		return printSetupResult(cmd.OutOrStdout(), result)
	},
}

// saveBridge is a var so tests can substitute a fake bridge store.
var saveBridge = config.SaveBridgeAt

func selectBridge(cmd *cobra.Command, bridges []hue.DiscoveredBridge) (hue.DiscoveredBridge, error) {
	if len(bridges) == 1 {
		return bridges[0], nil
	}
	if jsonEnabled(cmd) {
		return hue.DiscoveredBridge{}, &bridgeSelectionError{bridges: bridges}
	}

	out := cmd.ErrOrStderr()
	if _, err := fmt.Fprintf(out, "Found %d bridges:\n\n", len(bridges)); err != nil {
		return hue.DiscoveredBridge{}, err
	}
	for i, b := range bridges {
		if _, err := fmt.Fprintf(out, "  [%d] %s  (%s)\n", i+1, b.InternalIPAddress, b.ID); err != nil {
			return hue.DiscoveredBridge{}, err
		}
	}

	reader := bufio.NewReader(cmd.InOrStdin())
	for {
		if _, err := fmt.Fprintf(out, "\nSelect a bridge (1-%d): ", len(bridges)); err != nil {
			return hue.DiscoveredBridge{}, err
		}
		line, readErr := reader.ReadString('\n')
		choice, err := strconv.Atoi(strings.TrimSpace(line))
		if err == nil && choice >= 1 && choice <= len(bridges) {
			return bridges[choice-1], nil
		}
		if readErr != nil {
			return hue.DiscoveredBridge{}, usagef("found %d bridges and no choice on stdin; pass one with --ip", len(bridges))
		}
		if _, err := fmt.Fprintln(out, "Invalid choice, try again."); err != nil {
			return hue.DiscoveredBridge{}, err
		}
	}
}

func printSetupResult(out io.Writer, result setupResult) error {
	_, err := fmt.Fprintf(out, "Setup complete.\n\n  bridge_ip  = %s\n\nSaved to %s.\n", result.BridgeIP, result.ConfigPath)
	return err
}

func init() {
	setupCmd.Flags().String("ip", "", "bridge address; skips cloud discovery")
	rootCmd.AddCommand(setupCmd)
}
