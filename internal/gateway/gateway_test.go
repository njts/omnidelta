package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func fakeGateway(t *testing.T) (*Client, *atomic.Int32) {
	t.Helper()
	var listCalls atomic.Int32
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("GET /v1/gateway/list", func(w http.ResponseWriter, r *http.Request) {
		listCalls.Add(1)
		fmt.Fprintf(w, `{"available":[],"connections":[
			{"id":"abc","provider":"typesafe","display_name":"TypeSafeAI","gateway_base_url":"%[1]s/v1/gateway/typesafe/abc"},
			{"id":"def","provider":"tigris","display_name":"Tigris","gateway_base_url":"%[1]s/v1/gateway/tigris/def/"}]}`, srv.URL)
	})
	mux.HandleFunc("GET /v1/gateway/typesafe/abc/v1/models", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"jev-latest"}]}`)
	})
	mux.HandleFunc("POST /v1/gateway/typesafe/abc/v1/systemone", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "want json", http.StatusUnsupportedMediaType)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":"slow down"}`)
	})
	mux.HandleFunc("GET /v1/gateway/tigris/def/_sprites/verify", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"credential_verified":true}`)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New()
	c.ListURL = srv.URL + "/v1/gateway/list"
	return c, &listCalls
}

func TestJSONThroughConnection(t *testing.T) {
	c, listCalls := fakeGateway(t)
	ctx := context.Background()

	var models struct {
		Models []struct{ Name string } `json:"models"`
	}
	if err := c.JSON(ctx, "typesafe", http.MethodGet, "/v1/models", nil, &models); err != nil {
		t.Fatal(err)
	}
	if len(models.Models) != 1 || models.Models[0].Name != "jev-latest" {
		t.Fatalf("models = %+v", models)
	}

	// A base URL with a trailing slash must not produce "//" in the path.
	var verify struct {
		OK bool `json:"credential_verified"`
	}
	if err := c.JSON(ctx, "tigris", http.MethodGet, "/_sprites/verify", nil, &verify); err != nil || !verify.OK {
		t.Fatalf("verify = %+v, %v", verify, err)
	}

	if n := listCalls.Load(); n != 1 {
		t.Errorf("gateway list fetched %d times, want 1 (cached)", n)
	}
}

func TestJSONStatusError(t *testing.T) {
	c, _ := fakeGateway(t)
	err := c.JSON(context.Background(), "typesafe", http.MethodPost, "/v1/systemone", map[string]string{"model": "jev-latest"}, nil)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want StatusError 429", err)
	}
}

func TestNotConnected(t *testing.T) {
	c, _ := fakeGateway(t)
	_, err := c.Connection(context.Background(), "github")
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("err = %v, want ErrNotConnected", err)
	}
	conns, _ := c.Connections(context.Background())
	if got := Providers(conns); len(got) != 2 || got[0] != "tigris" || got[1] != "typesafe" {
		t.Fatalf("Providers = %v", got)
	}
}
