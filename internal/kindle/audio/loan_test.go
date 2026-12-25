package audio

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// stockService plays the firmware's Bluetooth service. Switching takes a while.
type stockService struct {
	t        *testing.T
	log      []string
	on       bool
	told     bool
	settle   int  // looks until it does as it was told
	stuck    bool // it never does
	failOn   int  // how often switching it on fails
	failOff  bool
	guarded  int
	released int
	clock    time.Time
}

func (s *stockService) state() bool {
	if s.settle > 0 && !s.stuck {
		if s.settle--; s.settle == 0 {
			s.on = s.told
			s.log = append(s.log, map[bool]string{true: "is on", false: "is off"}[s.on])
		}
	}
	return s.on
}

func (s *stockService) loan() *loan {
	return &loan{
		set: func(on bool) error {
			if s.settle > 0 && !s.stuck {
				s.t.Error("switched the service while it was still switching")
			}
			if on && s.failOn > 0 {
				s.failOn--
				s.log = append(s.log, "on failed")
				return errors.New("no answer")
			}
			if !on && s.failOff {
				s.log = append(s.log, "off failed")
				return errors.New("no answer")
			}
			s.log = append(s.log, map[bool]string{true: "on", false: "off"}[on])
			if s.told, s.settle = on, 0; s.on != on {
				s.settle = 30
			}
			return nil
		},
		running: s.state,
		free:    func() bool { return !s.state() },
		ready:   s.state,
		cut: func() error {
			if s.state() {
				s.t.Error("took the power from a chip that the service uses")
			}
			s.log = append(s.log, "cut")
			return nil
		},
		protect: func() (func(), error) {
			s.guarded++
			return func() { s.released++ }, nil
		},
		now:   func() time.Time { return s.clock },
		pause: func(d time.Duration) { s.clock = s.clock.Add(d) },
	}
}

func TestLoan(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx      context.Context
		prepare  func(*stockService)
		meantime func(*stockService)
		take     error
		give     error
		want     string
		guarded  int // still, at the end
	}{
		"a call": {want: "off, is off, cut, on, is on"},
		// Leaving before the service has stopped must not catch it half way.
		"given up at once": {ctx: canceled, take: context.Canceled, want: "off, is off, cut, on, is on"},
		"does not stop":    {prepare: func(s *stockService) { s.stuck = true }, take: errStock, want: "off, on"},
		"does not answer":  {prepare: func(s *stockService) { s.failOff = true }, take: errors.New("no answer"), want: "off failed, on"},
		"switched on in Quick Settings": {
			meantime: func(s *stockService) { s.on, s.told = true, true; s.log = append(s.log, "by hand") },
			want:     "off, is off, by hand, on",
		},
		"cannot be switched on": {prepare: func(s *stockService) { s.failOn = 1 }, give: errors.New("no answer"), want: "off, is off, cut, on failed", guarded: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := &stockService{t: t, on: true, told: true}
			if tc.prepare != nil {
				tc.prepare(s)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = t.Context()
			}
			l := s.loan()
			same := func(got, want error) bool {
				return got == nil && want == nil || got != nil && want != nil && (errors.Is(got, want) || strings.Contains(got.Error(), want.Error()))
			}
			err := l.take(ctx)
			if !same(err, tc.take) {
				t.Errorf("take: %v", err)
			}
			if err == nil {
				if s.state() {
					t.Error("borrowed a chip that is in use")
				}
				if tc.meantime != nil {
					tc.meantime(s)
				}
				if err := l.give(); !same(err, tc.give) {
					t.Errorf("give: %v", err)
				}
			}
			if got := strings.Join(s.log, ", "); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
			if s.guarded-s.released != tc.guarded || (l.safe != nil) != (tc.guarded > 0) {
				t.Errorf("guarded %d times, released %d", s.guarded, s.released)
			}
		})
	}
}

// A service that could not be switched on is still protected during the next
// call, by the same guard, and that call can make it good.
func TestLoanAfterTrouble(t *testing.T) {
	s := &stockService{t: t, on: true, told: true, failOn: 1}
	l := s.loan()
	if l.take(t.Context()) != nil || l.give() == nil {
		t.Fatal("expected trouble")
	}
	if l.take(t.Context()) != nil || l.give() != nil {
		t.Fatal("no way out of it")
	}
	if s.guarded != 1 || s.released != 1 || !s.on || !slices.Equal(s.log, strings.Split("off,is off,cut,on failed,off,cut,on,is on", ",")) {
		t.Errorf("%v, guarded %d, released %d", s.log, s.guarded, s.released)
	}
	// It is switched on, but does not work.
	s = &stockService{t: t, on: true, told: true}
	l = s.loan()
	if l.take(t.Context()) != nil {
		t.Fatal("take")
	}
	s.stuck = true
	if err := l.give(); !errors.Is(err, errGone) || s.released != 0 {
		t.Errorf("%v, released %d", err, s.released)
	}
}
