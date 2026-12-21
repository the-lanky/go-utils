package gologger

import (
	"slices"
	"sync"

	"go.uber.org/zap"
)

var (
	fallbackMu   sync.RWMutex
	fallbackOpts []Option
)

// SetFallback sets the options for the loggers that this module's packages
// build when they are given a nil logger. Call it once in main, before
// opening clients. They are applied after the package's own settings, so
// they win. Example: SetFallback(SetFileOutput(false)) keeps every fallback
// logger on stdout. Calling it again replaces the earlier options; with no
// options, fallbacks go back to the NewLogger defaults. Loggers built
// before the call keep their settings.
func SetFallback(opts ...Option) {
	fallbackMu.Lock()
	defer fallbackMu.Unlock()
	fallbackOpts = slices.Clone(opts)
}

// Fallback builds the logger a package uses when it is given a nil logger.
// The options are applied in this order, the last one winning: the
// NewLogger defaults, serviceName set to component, opts (the package's
// own settings, such as production mode from its config), then the options
// set with SetFallback. Like NewLogger, it never replaces the global Logger.
func Fallback(component string, opts ...Option) *zap.Logger {
	fallbackMu.RLock()
	user := fallbackOpts
	fallbackMu.RUnlock()

	all := make([]Option, 0, len(opts)+len(user)+1)
	all = append(all, SetServiceName(component))
	all = append(all, opts...)
	all = append(all, user...)
	return NewLogger(all...)
}
