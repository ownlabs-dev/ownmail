// Package errorreports sends anonymous error reports to OwnMail's
// developers, when the person running the server has turned them on.
//
// A report holds only what is listed in Report: what kind of failure it
// was, the type of the error, the place in OwnMail's code (function names,
// file names and lines), the version and the system it runs on, and a
// random id of this installation. Never a message text, an address, a
// domain, a host name or anything from a request or a mailbox: a report is
// built from an allowlist of fields, and what the error reporting library
// would add on its own (host name, breadcrumbs, request data, modules) is
// dropped before sending (clean).
//
// Reports come from three places: crashes of the whole program (written by
// the Go runtime to a file, see CrashFile, and sent at the next start),
// panics while answering a web request (Recover) and errors written to the
// log (LogHandler). At most maxPerHour reports go out an hour, so a
// failure that repeats in a loop does not send thousands.
package errorreports

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/getsentry/sentry-go"
)

// DSN is where reports go, set when a release is built
// (-ldflags "-X github.com/ownlabs-dev/ownmail/internal/errorreports.DSN=…").
// "" means this build cannot send reports, and the choice is not offered.
var DSN string

// module is the import path of OwnMail's own code.
const module = "github.com/ownlabs-dev/ownmail/"

const (
	// maxPerHour bounds the reports of one installation.
	maxPerHour = 60
	// maxPending bounds the reports kept until the choice is known.
	maxPending = 5
	// maxFrames bounds the frames of a report.
	maxFrames = 50
)

// Kinds of reports.
const (
	KindCrash = "crash" // the program stopped
	KindPanic = "panic" // a web request failed badly, the program went on
	KindError = "error" // an error was written to the log
)

// Report is everything one report holds.
type Report struct {
	Kind string `json:"kind"`
	// Type is the type of the error ("*fs.PathError"), or of what the
	// program panicked with.
	Type string `json:"type"`
	// Detail is only ever a text that comes from Go itself: a runtime
	// error ("index out of range [3] with length 2") or a system error
	// ("no space left on device"); "" otherwise.
	Detail string `json:"detail"`
	// Place is the function where it happened.
	Place   string  `json:"place"`
	Frames  []Frame `json:"frames"`
	Version string  `json:"version"`
	System  string  `json:"system"` // "linux/amd64"
	// Installation is the random id of this installation, made new each
	// time reports are turned on.
	Installation string `json:"installation"`
}

// Frame is one place in the call stack, newest first.
type Frame struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

// NewID returns a new random id for an installation.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Reporter sends reports while turned on.
type Reporter struct {
	version string
	now     func() time.Time
	// send hands a report on; nil when the build has no DSN.
	send func(Report)
	// flush waits for reports under way.
	flush func(time.Duration)

	mu sync.Mutex
	on bool
	id string
	// decided: SetEnabled was called. Until then reports (a crash of the
	// last run, errors while starting) wait in pending.
	decided bool
	pending []Report
	hour    time.Time
	inHour  int
}

// New returns a reporter for this version, off until SetEnabled. Without a
// DSN it never sends anything.
func New(version string) (*Reporter, error) {
	r := &Reporter{version: version, now: time.Now}
	if DSN == "" {
		return r, nil
	}
	c, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:         DSN,
		Release:     "ownmail@" + version,
		Environment: "production",
		// The library's own additions (modules, environment, host name)
		// stay off; clean drops whatever else it adds.
		Integrations:   func([]sentry.Integration) []sentry.Integration { return nil },
		SendDefaultPII: false,
		ServerName:     "-",
		BeforeSend:     func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event { return clean(e) },
		// The older transport, which takes a custom Transport for tests and
		// sends in the background.
		DisableTelemetryBuffer: true,
	})
	if err != nil {
		return nil, fmt.Errorf("error reports: %w", err)
	}
	r.send = func(rep Report) { c.CaptureEvent(toEvent(rep), nil, nil) }
	r.flush = func(d time.Duration) { c.Flush(d) }
	return r, nil
}

// Available tells whether this build can send reports.
func (r *Reporter) Available() bool { return r != nil && r.send != nil }

// SetEnabled turns reports on with the installation's id, or off. Crashes
// found at start are sent once reports are on, and dropped when off.
func (r *Reporter) SetEnabled(on bool, id string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.on, r.id, r.decided = on && r.send != nil, id, true
	pending := r.pending
	r.pending = nil
	r.mu.Unlock()
	for _, rep := range pending {
		r.report(rep)
	}
}

// Example is a report as it would be sent, for the settings to show.
func (r *Reporter) Example(id string) Report {
	rep := Report{
		Kind:   KindError,
		Type:   "*fs.PathError",
		Detail: "no space left on device",
		Place:  "github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).store",
		Frames: []Frame{
			{Function: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).store", File: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd/session.go", Line: 727},
			{Function: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).Data", File: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd/session.go", Line: 612},
		},
		Installation: id,
	}
	r.stamp(&rep)
	return rep
}

func (r *Reporter) stamp(rep *Report) {
	rep.Version = r.version
	rep.System = runtime.GOOS + "/" + runtime.GOARCH
}

// Flush waits up to d for reports under way.
func (r *Reporter) Flush(d time.Duration) {
	if r != nil && r.flush != nil {
		r.flush(d)
	}
}

// report sends rep if reports are on and the hour's reports are not used
// up.
func (r *Reporter) report(rep Report) {
	if r == nil || r.send == nil {
		return
	}
	r.mu.Lock()
	if !r.decided {
		r.mu.Unlock()
		r.keep(rep)
		return
	}
	if !r.on {
		r.mu.Unlock()
		return
	}
	now := r.now()
	if now.Sub(r.hour) >= time.Hour {
		r.hour, r.inHour = now, 0
	}
	if r.inHour >= maxPerHour {
		r.mu.Unlock()
		return
	}
	r.inHour++
	rep.Installation = r.id
	r.mu.Unlock()
	r.stamp(&rep)
	r.send(rep)
}

// keep holds rep until the choice is known.
func (r *Reporter) keep(rep Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) < maxPending {
		r.pending = append(r.pending, rep)
	}
}

// std is the reporter the log handler and Recover use.
var std atomic.Pointer[Reporter]

// Use makes r the reporter of LogHandler and Recover.
func Use(r *Reporter) { std.Store(r) }

// typeName is the type of v, for a report.
func typeName(v any) string {
	if v == nil {
		return "nil"
	}
	return reflect.TypeOf(v).String()
}

// wrappers are error types that only add text around another error.
var wrappers = map[string]bool{"*fmt.wrapError": true, "*fmt.wrapErrors": true, "*errors.errorString": true, "*errors.joinError": true}

// errorFacts are the type of err (the outermost one that is more than
// added text) and a detail if it comes from Go itself.
func errorFacts(err error) (typ, detail string) {
	for e := err; e != nil; e = errors.Unwrap(e) {
		switch v := e.(type) {
		case syscall.Errno:
			detail = v.Error()
		case runtime.Error:
			detail = runtimeText(v.Error())
		}
		if t := typeName(e); typ == "" && !wrappers[t] {
			typ = t
		}
	}
	if typ == "" {
		typ = typeName(err)
	}
	return typ, detail
}

// runtimeText keeps a runtime error's text, which Go writes itself, short
// and on one line.
func runtimeText(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// frames turns program counters into frames, newest first, leaving out
// the runtime's own frames above a panic and those of this package and
// log/slog.
func frames(pcs []uintptr) []Frame {
	var out []Frame
	it := runtime.CallersFrames(pcs)
	for {
		f, more := it.Next()
		switch {
		case f.Function == "runtime.gopanic" || f.Function == "runtime.panicmem" || strings.HasPrefix(f.Function, "runtime.panic") || f.Function == "runtime.sigpanic" || f.Function == "runtime.goPanicIndex":
			out = out[:0] // what came before is the recovering code
		case strings.HasPrefix(f.Function, "log/slog."),
			strings.HasPrefix(f.Function, module+"internal/errorreports.") && !strings.HasSuffix(f.File, "_test.go"):
		case f.Function != "":
			out = append(out, Frame{Function: f.Function, File: fileOf(f.Function, f.File), Line: f.Line})
		}
		if !more || len(out) >= maxFrames {
			break
		}
	}
	return out
}

// fileOf names a source file by the package of its function and its base
// name, never by the directory it was built in (which can hold a user
// name).
func fileOf(function, file string) string {
	base := file[strings.LastIndexAny(file, `/\`)+1:]
	return pkgOf(function) + "/" + base
}

// pkgOf is the import path of a function's package:
// "example.com/a/b.(*T).m" → "example.com/a/b".
func pkgOf(function string) string {
	slash := strings.LastIndex(function, "/")
	if dot := strings.Index(function[slash+1:], "."); dot >= 0 {
		return function[:slash+1+dot]
	}
	return function
}

// own tells whether a function is OwnMail's own code (its packages and
// the command, package main).
func own(function string) bool {
	return strings.HasPrefix(function, module) || strings.HasPrefix(function, "main.")
}

// place is the newest frame of OwnMail's own code, else the newest frame.
func place(fs []Frame) string {
	for _, f := range fs {
		if own(f.Function) {
			return f.Function
		}
	}
	if len(fs) > 0 {
		return fs[0].Function
	}
	return "unknown"
}

// toEvent turns a report into the library's event.
func toEvent(rep Report) *sentry.Event {
	e := sentry.NewEvent()
	e.Level = sentry.LevelError
	if rep.Kind == KindCrash {
		e.Level = sentry.LevelFatal
	}
	st := &sentry.Stacktrace{}
	// The library wants the oldest frame first.
	for i := len(rep.Frames) - 1; i >= 0; i-- {
		f := rep.Frames[i]
		st.Frames = append(st.Frames, sentry.Frame{
			Function: f.Function[len(pkgOf(f.Function))+1:],
			Module:   pkgOf(f.Function),
			Filename: f.File,
			Lineno:   f.Line,
			InApp:    own(f.Function),
		})
	}
	value := rep.Detail
	if value == "" {
		value = "in " + shortName(rep.Place)
	}
	e.Exception = []sentry.Exception{{Type: rep.Type, Value: value, Stacktrace: st,
		Mechanism: &sentry.Mechanism{Type: rep.Kind, Handled: boolPtr(rep.Kind == KindError)}}}
	e.Tags = map[string]string{"kind": rep.Kind, "system": rep.System}
	e.User = sentry.User{ID: rep.Installation}
	e.Release = "ownmail@" + rep.Version
	return e
}

func boolPtr(b bool) *bool { return &b }

// shortName drops the module path from a function name.
func shortName(function string) string {
	return function[strings.LastIndex(function, "/")+1:]
}

// clean keeps only the fields toEvent sets, so nothing the library added
// on its way (host name, contexts, breadcrumbs, request, modules, extra
// data) is sent.
func clean(e *sentry.Event) *sentry.Event {
	if e == nil || len(e.Exception) == 0 {
		return nil
	}
	out := &sentry.Event{
		EventID:     e.EventID,
		Timestamp:   e.Timestamp,
		Level:       e.Level,
		Platform:    "go",
		Release:     e.Release,
		Environment: e.Environment,
		Tags:        map[string]string{"kind": e.Tags["kind"], "system": e.Tags["system"]},
		User:        sentry.User{ID: e.User.ID},
		Sdk:         sentry.SdkInfo{Name: e.Sdk.Name, Version: e.Sdk.Version},
	}
	for _, x := range e.Exception {
		c := sentry.Exception{Type: x.Type, Value: x.Value, Module: x.Module, Mechanism: x.Mechanism}
		if x.Stacktrace != nil {
			st := &sentry.Stacktrace{}
			for _, f := range x.Stacktrace.Frames {
				st.Frames = append(st.Frames, sentry.Frame{Function: f.Function, Module: f.Module, Filename: f.Filename, Lineno: f.Lineno, InApp: f.InApp})
			}
			c.Stacktrace = st
		}
		out.Exception = append(out.Exception, c)
	}
	return out
}
