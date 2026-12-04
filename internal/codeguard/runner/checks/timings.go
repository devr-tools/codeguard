package checks

import (
	"runtime"
	"strings"

	runnersupport "github.com/devr-tools/codeguard/internal/codeguard/runner/support"
	"github.com/devr-tools/codeguard/internal/codeguard/scantiming"
)

const codeguardPackagePrefix = "github.com/devr-tools/codeguard/internal/codeguard/"

func noTiming() {}

// startTargetPassTiming times one whole-target visit pass. The visit hooks
// carry no pass id, so the pass is named after the check function that asked
// for it (e.g. quality.detectCodeClones). The stack walk only happens when
// timings are on.
func startTargetPassTiming(sc runnersupport.Context) func() {
	if sc.Timings == nil {
		return noTiming
	}
	return sc.Timings.Start(scantiming.KindTargetPass, targetPassCaller())
}

// targetPassCaller returns the innermost caller outside the runner and the
// shared checks/support helpers, trimmed to "package.function".
func targetPassCaller() string {
	pcs := make([]uintptr, 16)
	// Skip runtime.Callers, targetPassCaller and startTargetPassTiming; the
	// visit hook closure itself is a runner frame and is skipped below.
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		name := strings.TrimPrefix(frame.Function, codeguardPackagePrefix)
		if name != frame.Function && !strings.HasPrefix(name, "runner/") && !strings.HasPrefix(name, "checks/support.") {
			return trimClosureSuffix(strings.TrimPrefix(name, "checks/"))
		}
		if !more {
			return "unknown"
		}
	}
}

// trimClosureSuffix folds closures into their enclosing function by dropping
// everything from the first ".funcN" closure suffix on.
func trimClosureSuffix(name string) string {
	if i := strings.Index(name, ".func"); i >= 0 {
		return name[:i]
	}
	return name
}
