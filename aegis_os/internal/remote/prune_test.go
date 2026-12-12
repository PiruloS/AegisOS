package remote

import (
	"testing"
	"time"
)

func TestAuthLimiterAndSessionsDoNotGrow(t *testing.T) {
	l := newAuthLimiter()
	l.fail("1.2.3.4")
	l.recent("1.2.3.4", time.Now().Add(2*loginFailWindow))
	if len(l.fails) != 0 {
		t.Fatalf("empty entry kept: %v", l.fails)
	}
	w := newWebSessions()
	for i := 0; i < 400; i++ {
		w.tokens[string(rune('a'+i%26))+time.Duration(i).String()] = time.Now().Add(time.Hour)
	}
	w.create()
	if len(w.tokens) > maxWebSessions {
		t.Fatalf("sessions not capped: %d", len(w.tokens))
	}
}
