package resilience

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCircuit(t *testing.T) {
	now := time.Now()
	b := New(Default(), "test", "one")
	b.now = func() time.Time { return now }
	check := func(state State, n int) {
		t.Helper()
		if s := b.Snapshot(); s.State != state || s.Failures != n {
			t.Fatal(s)
		}
	}
	do := func(r Result) {
		p := b.Acquire()
		if p == nil {
			t.Fatal("rejected")
		}
		p.Record(r)
		p.Release()
	}
	check(Closed, 0)
	do(Failure)
	check(Closed, 1)
	do(Success)
	check(Closed, 0)
	late := b.Acquire()
	for range 5 {
		do(Failure)
	}
	late.Record(Success)
	late.Release()
	check(Open, 5)
	if b.Acquire() != nil {
		t.Fatal("open admitted")
	}
	now = now.Add(15 * time.Second)
	probe := b.Acquire()
	check(HalfOpen, 5)
	if probe == nil || b.Acquire() != nil {
		t.Fatal("probe exclusivity")
	}
	probe.Release()
	probe.Release()
	do(Failure)
	check(Open, 6)
	if b.Available() {
		t.Fatal("cooldown not restarted")
	}
	now = now.Add(15 * time.Second)
	do(Success)
	check(HalfOpen, 0)
	do(Success)
	check(Closed, 0)
	if b.Snapshot().InFlight != 0 {
		t.Fatal("leaked")
	}
}

func TestBulkhead(t *testing.T) {
	p := Default()
	p.MaxConcurrentRequests = 2
	b := New(p, "test", "one")
	a, c := b.Acquire(), b.Acquire()
	if b.Acquire() != nil {
		t.Fatal("overflow")
	}
	p.MaxConcurrentRequests = 1
	b.Configure(p)
	a.Release()
	a.Release()
	if b.Available() {
		t.Fatal("limit shrink")
	}
	c.Release()
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 100 {
				if slot := b.Acquire(); slot != nil {
					if b.Snapshot().InFlight != 1 {
						t.Error("capacity")
					}
					slot.Record(Success)
					slot.Release()
				}
			}
		})
	}
	wg.Wait()
	if b.Snapshot().InFlight != 0 {
		t.Fatal("leaked")
	}
}

func TestClassification(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 429, 200, 500, 502, 503, 504} {
		o := Classify(nil, code, nil)
		if o.Retry != (code >= 502) || (o.Result == Failure) != (code >= 500) {
			t.Fatal(code, o)
		}
	}
	for _, err := range []error{context.Canceled, x509.UnknownAuthorityError{}, errors.New("malformed request")} {
		if o := Classify(nil, 0, err); o.Retry || o.Result != Neutral {
			t.Fatal(o)
		}
	}
	if !Classify(nil, 0, &net.OpError{Err: errors.New("reset")}).Retry || Classify(context.Canceled, 0, context.DeadlineExceeded).Result != Neutral {
		t.Fatal("network classification")
	}
	for _, method := range []string{"POST", "PATCH", "DELETE", "PUT", "HEAD", "GET"} {
		r := httptest.NewRequest(method, "/", nil)
		if Replayable(r) != (method == "GET" || method == "HEAD") {
			t.Fatal(method)
		}
		r.Header.Set("Upgrade", "websocket")
		if Replayable(r) || Replayable(httptest.NewRequest(method, "/", strings.NewReader("x"))) {
			t.Fatal("unsafe replay")
		}
	}
}

func TestPolicyAndJitter(t *testing.T) {
	p := Default()
	if !p.Valid() {
		t.Fatal(p)
	}
	for i, maxDelay := range map[int]time.Duration{1: 100, 2: 200, 3: 400, 4: 800, 5: 1000, 1 << 30: 1000} {
		for range 100 {
			if d := p.Delay(i); d < 0 || d > maxDelay*time.Millisecond {
				t.Fatal(d)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if Wait(ctx, time.Hour) != context.Canceled {
		t.Fatal("wait")
	}
	p.RetryBaseDelayMS = 1001
	if p.Valid() {
		t.Fatal("invalid range")
	}
	p = Default()
	p.MaxRetries = 6
	if p.Valid() {
		t.Fatal("unbounded retries")
	}
}
