// Package perf holds the end-to-end runtime performance harness for the
// serial assistant.
//
// The harness is test-only and build-tagged (`perf`), so the normal suite
// (`go test ./...`) stays fast and unchanged:
//
//	go test -tags perf ./internal/perf -run 'TestRuntime' -v -timeout 15m
//	go test -tags perf ./internal/perf -run '^$' -bench . -benchmem -count=3
//
// It drives the production packages through their public API only: a Session
// over a VIRTUAL_IOT port (or a synthetic in-process port), and a full
// app.Model with the window replaced by a direct updater. Measurements are
// CPU/runtime numbers on this machine; they are not GPU frames and not a real
// UART/USB line.
package perf
