//go:build !cagepprof

package observability

import "net/http"

// ProfileHandler returns nothing in a build without the cagepprof tag: the
// profiler is not linked in, so the switch opens the metrics endpoint but no
// profiler. A release build stays smaller this way.
func ProfileHandler() http.Handler { return nil }
