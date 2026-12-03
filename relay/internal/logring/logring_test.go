package logring

import (
	"io"
	"log/slog"
	"testing"
)

func TestRingCaptureAndRecent(t *testing.T) {
	base := slog.NewTextHandler(io.Discard, nil)
	handler := Wrap(base, 3)
	logger := slog.New(handler)
	logger.Info("one")
	logger.Warn("two")
	logger.Error("three")
	logger.Info("four")

	recent := Recent(10)
	if len(recent) != 3 {
		t.Fatalf("recent = %d, want 3", len(recent))
	}
	if recent[0].Message != "four" || recent[2].Message != "two" {
		t.Fatalf("recent order = %+v", recent)
	}
}
