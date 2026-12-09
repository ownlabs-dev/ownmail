//go:build !e2etest

package probe

import "log/slog"

// e2eHooks does nothing outside end-to-end test builds (e2e.go).
func e2eHooks(*testHooks, *slog.Logger) {}
