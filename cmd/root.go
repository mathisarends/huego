package cmd

import (
	"context"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags "-X ...cmd.version=...".
var version = "dev"

var rootCmd = &cobra.Command{
	Use:           "huego",
	Short:         "A Philips Hue CLI backed by the local CLIP v2 API",
	Version:       version,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// wantsJSON also scans the raw arguments because flag parsing stops at the
// first bad flag, which may come before --json.
func wantsJSON(cmd *cobra.Command) bool {
	enabled := false
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "--json" {
			enabled = true
			continue
		}
		if value, ok := strings.CutPrefix(arg, "--json="); ok {
			if parsed, err := strconv.ParseBool(value); err == nil {
				enabled = parsed
			}
			continue
		}
		if name, ok := strings.CutPrefix(arg, "--"); ok && !strings.Contains(name, "=") {
			flag := cmd.Flags().Lookup(name)
			if flag == nil {
				flag = cmd.InheritedFlags().Lookup(name)
			}
			if flag != nil && flag.NoOptDefVal == "" {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") {
			short := arg[1:]
			for j := range len(short) {
				flag := cmd.Flags().ShorthandLookup(short[j : j+1])
				if flag == nil || flag.NoOptDefVal != "" {
					continue
				}
				if j == len(short)-1 {
					i++
				}
				break
			}
		}
	}
	return enabled
}

func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	prepareCommands()
	cmd, err := rootCmd.ExecuteContextC(ctx)
	if err != nil {
		stop()
		if cmd == nil {
			cmd = rootCmd
		}
		os.Exit(reportError(os.Stderr, err, wantsJSON(cmd)))
	}
}
