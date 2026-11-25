// Package objstore keeps snapshots and other blobs: in Tigris through its
// connector on a Sprite, or in a folder on local disk without it.
package objstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

// ErrNotFound means no object has the key.
var ErrNotFound = errors.New("object not found")

// Store keeps blobs by key, such as "snapshots/<source>/<time>.txt".
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Name() string
}

func checkKey(key string) error {
	if key == "" || !filepath.IsLocal(key) || path.Clean(key) != key || strings.Contains(key, `\`) {
		return fmt.Errorf("objstore: bad key %q", key)
	}
	return nil
}

// Disk keeps objects under a folder. Keys cannot leave it.
type Disk struct{ Root string }

func (d Disk) Name() string { return "disk" }

func (d Disk) Put(_ context.Context, key string, data []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := os.MkdirAll(d.Root, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(d.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if dir := path.Dir(key); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return root.WriteFile(key, data, 0o644)
}

func (d Disk) Get(_ context.Context, key string) ([]byte, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	b, err := root.ReadFile(key)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, err
}

// Tigris keeps objects in a Tigris bucket through the Tigris connector; the
// gateway signs the requests, so no key is held here.
type Tigris struct {
	GW     *gateway.Client
	Bucket string
}

const tigrisProvider = "tigris"

func (t *Tigris) Name() string { return "tigris" }

// EnsureBucket creates the bucket if it does not exist.
func (t *Tigris) EnsureBucket(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := t.GW.Do(ctx, tigrisProvider, http.MethodPut, "/"+t.Bucket, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusConflict {
		// The bucket exists. It is ours if we can read from it.
		check, err := t.GW.Do(ctx, tigrisProvider, http.MethodGet, "/"+t.Bucket+"?max-keys=1", nil, "")
		if err != nil {
			return err
		}
		check.Body.Close()
		if check.StatusCode/100 == 2 {
			return nil
		}
	}
	return &gateway.StatusError{Provider: tigrisProvider, Path: "/" + t.Bucket, Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}
}

func (t *Tigris) Put(ctx context.Context, key string, data []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := t.GW.Do(ctx, tigrisProvider, http.MethodPut, "/"+t.Bucket+"/"+key, bytes.NewReader(data), "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &gateway.StatusError{Provider: tigrisProvider, Path: key, Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return nil
}

// maxObject is the largest object Get reads in one request; Tigris through
// the gateway serves at most 8 MiB per response. Snapshots are far smaller.
const maxObject = 8 << 20

func (t *Tigris) Get(ctx context.Context, key string) ([]byte, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := t.GW.Do(ctx, tigrisProvider, http.MethodGet, "/"+t.Bucket+"/"+key, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &gateway.StatusError{Provider: tigrisProvider, Path: key, Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxObject))
}

// BucketName returns this install's bucket name, kept in file so it stays
// the same across restarts. Tigris bucket names are global, so a new
// install picks a random one.
func BucketName(file string) (string, error) {
	if b, err := os.ReadFile(file); err == nil {
		if name := strings.TrimSpace(string(b)); name != "" {
			return name, nil
		}
	}
	var r [5]byte
	if _, err := rand.Read(r[:]); err != nil {
		return "", err
	}
	name := "omnidelta-" + hex.EncodeToString(r[:])
	if err := os.WriteFile(file, []byte(name+"\n"), 0o600); err != nil {
		return "", err
	}
	return name, nil
}
