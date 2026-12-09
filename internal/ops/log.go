// Builds the slog JSON logger used by every binary, tagged with the service name.
// Level comes from config.
// Nothing else.

package ops

import (
	"log/slog"
	"os"
)

func NewLogger(level, service string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l})).With("service", service)
}
