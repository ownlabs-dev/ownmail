package errorreports

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// LogHandler wraps h: records at level Error and above also become reports.
// Only the type of the error attributes and the place of the call are
// used; the message and the other attributes stay in the log.
func LogHandler(h slog.Handler) slog.Handler { return logHandler{h} }

type logHandler struct{ slog.Handler }

func (l logHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		if rep := std.Load(); rep.Available() {
			rep.report(logReport(r))
		}
	}
	return l.Handler.Handle(ctx, r)
}

func (l logHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return logHandler{l.Handler.WithAttrs(as)}
}

func (l logHandler) WithGroup(name string) slog.Handler {
	return logHandler{l.Handler.WithGroup(name)}
}

func logReport(r slog.Record) Report {
	rep := Report{Kind: KindError, Type: "error"}
	r.Attrs(func(a slog.Attr) bool {
		if err, ok := a.Value.Any().(error); ok && a.Value.Kind() == slog.KindAny {
			rep.Type, rep.Detail = errorFacts(err)
			return false
		}
		return true
	})
	// frames leaves out this package's and log/slog's frames, so the
	// stack starts at the logging call.
	pcs := make([]uintptr, maxFrames+10)
	n := runtime.Callers(1, pcs)
	rep.Frames = frames(pcs[:n])
	rep.Place = place(rep.Frames)
	return rep
}

// Recover wraps h: a panic while answering a request becomes a report and
// panics on, so net/http logs it and closes the connection as before.
func Recover(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v != http.ErrAbortHandler {
				if rep := std.Load(); rep.Available() {
					rep.report(panicReport(v))
				}
			}
			panic(v)
		}()
		h.ServeHTTP(w, r)
	})
}

func panicReport(v any) Report {
	rep := Report{Kind: KindPanic, Type: typeName(v)}
	if err, ok := v.(error); ok {
		rep.Type, rep.Detail = errorFacts(err)
	}
	pcs := make([]uintptr, maxFrames+10)
	n := runtime.Callers(1, pcs)
	rep.Frames = frames(pcs[:n])
	rep.Place = place(rep.Frames)
	return rep
}

// maxCrashFile bounds how much of a crash file is read.
const maxCrashFile = 1 << 20

// CrashFile makes the Go runtime write the output of a crash to path (as
// well as to standard error). A crash written there by the last run is
// read, kept for r until the choice is known (SetEnabled) and the file
// emptied.
func CrashFile(r *Reporter, path string) error {
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if len(b) > maxCrashFile {
			b = b[:maxCrashFile]
		}
		if rep, ok := parseCrash(b); ok && r.Available() {
			r.keep(rep)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("crash file: %w", err)
	}
	defer f.Close() // SetCrashOutput keeps its own duplicate
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// parseCrash reads the output of a crash: the first line ("panic: …" or
// "fatal error: …") and the stack of the goroutine that crashed.
func parseCrash(b []byte) (Report, bool) {
	rep := Report{Kind: KindCrash, Type: "panic"}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), maxCrashFile)
	state := 0 // 0: before the first line, 1: before the goroutine, 2: in it
	var fn string
lines:
	for sc.Scan() {
		line := sc.Text()
		switch state {
		case 0:
			if v, ok := strings.CutPrefix(line, "panic: "); ok {
				// Only a runtime error is Go's own text; any other value is
				// left out, since it can hold anything.
				if text, ok := strings.CutPrefix(v, "runtime error: "); ok {
					rep.Type, rep.Detail = "runtime.Error", runtimeText("runtime error: "+strings.TrimSuffix(text, " [recovered]"))
				}
				state = 1
			} else if v, ok := strings.CutPrefix(line, "fatal error: "); ok {
				rep.Type, rep.Detail = "fatal error", runtimeText(v)
				state = 1
			}
		case 1:
			if strings.HasPrefix(line, "goroutine ") && strings.HasSuffix(line, ":") {
				state = 2
			}
		case 2:
			if line == "" {
				break lines // the end of the crashed goroutine
			}
			if file, ok := strings.CutPrefix(line, "\t"); ok {
				if fn == "" {
					continue
				}
				path, ln := file, 0
				if sp := strings.LastIndex(path, " +0x"); sp >= 0 {
					path = path[:sp]
				}
				if c := strings.LastIndex(path, ":"); c >= 0 {
					ln, _ = strconv.Atoi(path[c+1:])
					path = path[:c]
				}
				if len(rep.Frames) < maxFrames {
					rep.Frames = append(rep.Frames, Frame{Function: fn, File: fileOf(fn, path), Line: ln})
				}
				fn = ""
				continue
			}
			fn = crashFunction(line)
		}
	}
	if state < 2 || len(rep.Frames) == 0 {
		return Report{}, false
	}
	// Leave out the runtime's frames above the panic.
	for i, f := range rep.Frames {
		if f.Function == "panic" || strings.HasPrefix(f.Function, "runtime.") {
			continue
		}
		rep.Frames = rep.Frames[i:]
		break
	}
	rep.Place = place(rep.Frames)
	return rep, true
}

// crashFunction is the function of a stack line without its arguments:
// "pkg.(*T).m(0x1, {0x2, 0x3})" → "pkg.(*T).m"; "created by pkg.f in
// goroutine 1" → "pkg.f".
func crashFunction(line string) string {
	if v, ok := strings.CutPrefix(line, "created by "); ok {
		v, _, _ = strings.Cut(v, " in goroutine")
		return v
	}
	if !strings.HasSuffix(line, ")") {
		return ""
	}
	depth := 0
	for i := len(line) - 1; i >= 0; i-- {
		switch line[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return line[:i]
			}
		}
	}
	return ""
}
