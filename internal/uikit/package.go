// Package uikit holds the reusable components of the serial assistant's
// native user interface: the two pieces of a debugging tool that are hard
// to get right, the scrolling terminal and the live multi-channel plot.
//
// # Why these are components and not views
//
// Each component is a plain model struct with a View(*ui.Context)
// ui.Element method, not a stored ui.Element. MyGo builds elements once
// per frame from values: a widget value kept in a field belongs to the
// frame that built it and goes stale in the next one. So a component
// holds its own data — a ui.TextBuffer, a ring of samples, a
// ui.ScrollState — and rebuilds the elements every frame.
//
// # Dependency direction
//
// This package imports github.com/egoist/mygo/ui, its chart subpackage, Onevra's
// components (for text and, through the frame theme, every color it draws), and
// the standard library. In particular it does NOT import internal/serial: the
// UI must stay testable against a mock driver, and a view that can name a
// *serial.Session cannot be exercised without one. The caller (the window)
// pushes received bytes and decoded samples in.
//
// # Threading
//
// The single rule that matters: Append and Push must be called on the
// thread that builds the view — the UI thread. Both mutate buffers that a
// frame reads without locking (the chart's sample slices especially have
// no lock at all), so calling them from a reader goroutine is a data
// race. Publish from a reader goroutine with mygo.Window.Update, which
// hops to the main thread, and the frames come out right.
//
// # Testing
//
// Both components are built for ui.NewTester: every View is a pure
// function of the component's fields, so a headless test drives them
// through tt.Click, tt.Scroll and tt.Advance without a window. The
// components take no clock of their own; they read c.Now() and the
// tester's clock stands still until tt.Advance moves it, so no test here
// sleeps.
package uikit
