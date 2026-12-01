package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

var errOutputClosed = errors.New("test output closed")

type oneLineWriter struct{ buf bytes.Buffer }

func (w *oneLineWriter) Write(data []byte) (int, error) {
	if strings.Contains(w.buf.String(), "\n") {
		return 0, errOutputClosed
	}
	return w.buf.Write(data)
}

func TestOneShotOutputFailuresPropagate(t *testing.T) {
	withClient(t, newFakeClient(t, homeFixture(t)))
	for _, args := range [][]string{
		{"light", "list"},
		{"light", "list", "--names"},
		{"light", "get", "Desk Lamp"},
	} {
		w := &oneLineWriter{}
		err := executeContext(t, context.Background(), w, args...)
		if !errors.Is(err, errOutputClosed) || w.buf.Len() == 0 {
			t.Fatalf("%v: err=%v out=%q", args, err, w.buf.String())
		}
	}
}
