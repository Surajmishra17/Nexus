package resilience

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"time"
)

func Replayable(r *http.Request) bool {
	return (r.Method == "GET" || r.Method == "HEAD") && (r.Body == nil || r.Body == http.NoBody) && r.ContentLength == 0 && len(r.TransferEncoding) == 0 && r.Header.Get("Upgrade") == ""
}

type Outcome struct {
	Result Result
	Retry  bool
	Reason string
}

// Classify takes the incoming context error separately from the attempt error.
func Classify(parentErr error, status int, err error) Outcome {
	if parentErr != nil || errors.Is(err, context.Canceled) {
		return Outcome{Neutral, false, "canceled"}
	}
	if err != nil {
		var cert *tls.CertificateVerificationError
		var unknown x509.UnknownAuthorityError
		var host x509.HostnameError
		var invalid x509.CertificateInvalidError
		var record tls.RecordHeaderError
		if errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &host) || errors.As(err, &invalid) || errors.As(err, &record) {
			return Outcome{Neutral, false, "tls"}
		}
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
			return Outcome{Failure, true, "timeout"}
		}
		var op *net.OpError
		if errors.As(err, &op) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
			return Outcome{Failure, true, "network"}
		}
		return Outcome{Neutral, false, "protocol_or_request"}
	}
	switch status {
	case 500:
		return Outcome{Failure, false, "server_error"}
	case 502, 503, 504:
		return Outcome{Failure, true, "transient_status"}
	}
	return Outcome{Success, false, "response"}
}

// Delay expects a validated policy. Doubling stops at the cap even for huge retry numbers.
func (p Policy) Delay(retry int) time.Duration {
	if !p.Valid() || retry < 1 {
		return 0
	}
	d, limit := p.RetryBaseDelayMS, p.RetryMaxDelayMS
	for ; retry > 1 && d < limit; retry-- {
		d = min(limit, 2*d)
	}
	return rand.N(time.Duration(d)*time.Millisecond + 1)
}

func Wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return ctx.Err()
	}
}
