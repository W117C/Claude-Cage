//go:build cagepprof

package observability

import (
	"net/http"
	"net/http/pprof"
)

// ProfileHandler serves the Go profiler on its own mux. The handlers are
// registered one by one, so the profiler never depends on the default mux
// that the rest of the process may share with a library.
//
// This build carries the profiler. A build without the cagepprof tag leaves
// the switch accepted but binds no profiler, which keeps the shipped binary
// smaller.
func ProfileHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}
