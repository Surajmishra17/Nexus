package resilience

import (
	"log/slog"
	"sync"
	"time"

	obs "nexus/internal/observability"
)

type State string

const (
	Closed   State = "CLOSED"
	Open     State = "OPEN"
	HalfOpen State = "HALF_OPEN"
)

type Result int

const (
	Neutral Result = iota
	Success
	Failure
)

type Snapshot struct {
	State                                   State
	Failures, Successes, InFlight, Capacity int
	Opened                                  time.Time
	Probe                                   bool
}

// CircuitBreaker shares one lock with its bulkhead so admission is all or nothing.
type CircuitBreaker struct {
	mu         sync.Mutex
	s          Snapshot
	generation uint64
	policy     Policy
	now        func() time.Time
	log        *slog.Logger
	lastBusy   time.Time
	Stats      *obs.Backend // immutable after construction
}

func New(p Policy, route, id string) *CircuitBreaker {
	return &CircuitBreaker{s: Snapshot{State: Closed, Capacity: p.MaxConcurrentRequests}, policy: p, now: time.Now, log: slog.With("route", route, "backend_id", id)}
}

func (b *CircuitBreaker) Configure(p Policy) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.policy = p
	b.s.Capacity = p.MaxConcurrentRequests
}

func (b *CircuitBreaker) Snapshot() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.s
}

// Observe never reserves a probe or changes the saturation log throttle.
func (b *CircuitBreaker) Observe(healthy bool) obs.State {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.s
	state := 0
	if s.State == Open {
		state = 1
	} else if s.State == HalfOpen {
		state = 2
	}
	return obs.State{Healthy: healthy, Available: healthy && s.InFlight < s.Capacity && b.ready(), Circuit: state, Capacity: s.Capacity, Busy: s.InFlight}
}

func (b *CircuitBreaker) available() bool {
	if b.s.InFlight >= b.s.Capacity {
		if now := b.now(); now.Sub(b.lastBusy) >= 5*time.Second {
			b.lastBusy = now
			b.log.Warn("backend saturated", "event", "saturated", "in_flight", b.s.InFlight)
		}
		return false
	}
	return b.ready()
}

func (b *CircuitBreaker) ready() bool {
	return !b.s.Probe && (b.s.State != Open || b.now().Sub(b.s.Opened) >= time.Duration(b.policy.OpenTimeoutMS)*time.Millisecond)
}

// Selectable counts capacity refusals only during real selection.
func (b *CircuitBreaker) Selectable() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.s.InFlight >= b.s.Capacity && b.Stats != nil {
		b.Stats.Rejected.Inc()
	}
	return b.available()
}

func (b *CircuitBreaker) Available() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.available()
}

func (b *CircuitBreaker) transition(to State) {
	b.log.Info("circuit transition", "event", "circuit_transition", "previous_state", b.s.State, "new_state", to, "failure_count", b.s.Failures)
	if b.Stats != nil {
		b.Stats.Transitions.WithLabelValues(string(b.s.State), string(to)).Inc()
	}
	b.generation++
	b.s.State = to
	b.s.Successes = 0
	if to == Open {
		b.s.Opened = b.now()
	}
	if to == Closed {
		b.s.Failures = 0
	}
}

// A permit has two lifetimes. Headers settle the circuit, body closure frees capacity.
type Permit struct {
	b               *CircuitBreaker
	generation      uint64
	record, release sync.Once
}

func (b *CircuitBreaker) Acquire() *Permit {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.available() {
		if b.s.InFlight >= b.s.Capacity && b.Stats != nil {
			b.Stats.Rejected.Inc()
		}
		return nil
	}
	if b.s.State == Open {
		b.transition(HalfOpen)
	}
	b.s.Probe = b.s.State == HalfOpen
	b.s.InFlight++
	return &Permit{b: b, generation: b.generation}
}

func (p *Permit) Record(result Result) {
	p.record.Do(func() {
		b := p.b
		b.mu.Lock()
		defer b.mu.Unlock()
		if p.generation != b.generation {
			return
		}
		b.s.Probe = false
		switch result {
		case Failure:
			b.s.Failures++
			if b.s.State == HalfOpen || b.s.Failures >= b.policy.FailureThreshold {
				b.transition(Open)
			}
		case Success:
			b.s.Failures = 0
			if b.s.State == HalfOpen {
				b.s.Successes++
				if b.s.Successes >= b.policy.SuccessThreshold {
					b.transition(Closed)
				}
			}
		}
	})
}

func (p *Permit) Release() {
	p.Record(Neutral)
	p.release.Do(func() {
		p.b.mu.Lock()
		p.b.s.InFlight--
		p.b.mu.Unlock()
	})
}
