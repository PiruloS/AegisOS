package arcade

import (
	"strings"
	"testing"
)

// W5: every launch error says what to do, in one fixed sentence per code.
func TestLaunchErrorTodoPerCode(t *testing.T) {
	codes := []string{LaunchMissingBios, LaunchCoreFailed, LaunchNeedsGPU, LaunchMissingCore, LaunchCrash}
	seen := map[string]string{}
	for _, c := range codes {
		td := LaunchTodo(c)
		if !strings.HasPrefix(td, "Que hacer: ") || len(td) < 25 {
			t.Fatalf("code %s: bad todo %q", c, td)
		}
		if prev, dup := seen[td]; dup {
			t.Fatalf("codes %s and %s share a todo", prev, c)
		}
		seen[td] = c
		l := &Launcher{}
		l.setLaunchError(c, "t", "m")
		if e := l.LastLaunchError(); e == nil || e.Todo != td {
			t.Fatalf("code %s: LastLaunchError todo=%v", c, e)
		}
	}
	if LaunchTodo("nope") != LaunchTodo(LaunchCrash) {
		t.Fatal("unknown code must get the generic sentence")
	}
}
