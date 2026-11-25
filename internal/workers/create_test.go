package workers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sprites "github.com/superfly/sprites-go"
)

// A worker whose creation fails for a reason that passes, such as a busy
// API, is created on a later try; one refused for good is not tried again.
func TestCreatingAWorkerTriesAgainAfterAPassingFailure(t *testing.T) {
	createPause = time.Millisecond
	for _, tt := range []struct {
		name     string
		failWith int // the status of the first two answers
		want     int32
		ok       bool
	}{
		{"busy API", http.StatusServiceUnavailable, 3, true},
		{"rate limited", http.StatusTooManyRequests, 3, true},
		{"refused", http.StatusForbidden, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var creates atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/sprites":
					if creates.Add(1) <= 2 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(tt.failWith)
						w.Write([]byte(`{"error":"busy","message":"try again"}`))
						return
					}
					w.WriteHeader(http.StatusCreated)
					w.Write([]byte(`{"name":"od-test-1"}`))
				default:
					http.NotFound(w, r) // no Sprite was made by a failed try
				}
			}))
			defer srv.Close()
			s := &Sprites{Client: sprites.New("token", sprites.WithBaseURL(srv.URL), sprites.WithDisableControl())}
			_, err := s.create(context.Background(), "od-test-1")
			if (err == nil) != tt.ok || creates.Load() != tt.want {
				t.Errorf("err = %v after %d tries; want ok=%v after %d", err, creates.Load(), tt.ok, tt.want)
			}
		})
	}
}
