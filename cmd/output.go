package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func jsonEnabled(cmd *cobra.Command) bool {
	enabled, _ := cmd.Flags().GetBool("json")
	return enabled
}

func writeJSON(cmd *cobra.Command, value any) (bool, error) {
	if !jsonEnabled(cmd) {
		return false, nil
	}
	return true, encodeJSON(cmd.OutOrStdout(), value)
}

func encodeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func writeProgress(cmd *cobra.Command, event, message string, retryIn time.Duration) error {
	if jsonEnabled(cmd) {
		return encodeJSON(cmd.ErrOrStderr(), struct {
			Event        string `json:"event"`
			Message      string `json:"message"`
			RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
		}{event, message, retryIn.Milliseconds()})
	}
	_, err := fmt.Fprintln(cmd.ErrOrStderr(), message)
	return err
}

// listing describes how a list command renders its items as a table and,
// with --names, as one name per line for dmenu-style pickers.
type listing[T any] struct {
	headers []string
	row     func(T) []string
	name    func(T) string
}

func writeList[T any](cmd *cobra.Command, items []T, l listing[T]) error {
	if items == nil {
		items = []T{}
	}
	if written, err := writeJSON(cmd, items); written || err != nil {
		return err
	}
	if namesEnabled(cmd) {
		targets := make([]string, len(items))
		for i, item := range items {
			targets[i] = l.name(item)
		}
		return writeNames(cmd.OutOrStdout(), targets)
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.ErrOrStderr(), "No results.")
		return err
	}
	rows := make([][]string, len(items))
	for i, item := range items {
		rows[i] = l.row(item)
	}
	return writeTable(cmd, l.headers, rows)
}

func writeNames(out io.Writer, targets []string) error {
	for _, target := range targets {
		if _, err := fmt.Fprintln(out, target); err != nil {
			return err
		}
	}
	return nil
}

func writeTable(cmd *cobra.Command, headers []string, rows [][]string) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, strings.Join(headers, "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(w, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return w.Flush()
}

// field is one "Label: value" line of a detail view; empty values are skipped.
type field struct {
	label string
	value string
}

func writeDetails(cmd *cobra.Command, value any, fields []field) error {
	if written, err := writeJSON(cmd, value); written || err != nil {
		return err
	}
	width := 0
	for _, f := range fields {
		width = max(width, len(f.label))
	}
	for _, f := range fields {
		if f.value == "" {
			continue
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%-*s  %s\n", width+1, f.label+":", f.value); err != nil {
			return err
		}
	}
	return nil
}

func addNamesFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("names", false, "print one target per line, for pickers like walker --dmenu or fzf")
}

func namesEnabled(cmd *cobra.Command) bool {
	names, _ := cmd.Flags().GetBool("names")
	return names
}

func init() {
	rootCmd.PersistentFlags().Bool("json", false, "write machine-readable JSON")
}
