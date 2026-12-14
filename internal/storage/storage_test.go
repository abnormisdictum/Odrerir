package storage

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeS3 is the smallest S3 server the Target methods need, for tests.
type fakeS3 struct {
	mu      sync.Mutex
	buckets map[string]map[string][]byte
	down    bool
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusNotImplemented) // not retried by the SDK
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	notFound := func(code string) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
	}
	switch {
	case bucket == "":
		io.WriteString(w, "<ListAllMyBucketsResult><Buckets></Buckets></ListAllMyBucketsResult>")
	case key == "" && r.Method == http.MethodPut:
		f.buckets[bucket] = map[string][]byte{}
	case key == "" && r.Method == http.MethodHead:
		if f.buckets[bucket] == nil {
			w.WriteHeader(http.StatusNotFound)
		}
	case key == "" && r.Method == http.MethodGet:
		keys := []string{}
		for k := range f.buckets[bucket] {
			if !strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		io.WriteString(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
		for _, k := range keys {
			fmt.Fprintf(w, "<Contents><Key>%s</Key></Contents>", k)
		}
		io.WriteString(w, "</ListBucketResult>")
	case f.buckets[bucket] == nil:
		notFound("NoSuchBucket")
	case r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.buckets[bucket][key] = b
	case r.Method == http.MethodGet:
		b, ok := f.buckets[bucket][key]
		if !ok {
			notFound("NoSuchKey")
			return
		}
		w.Write(b)
	case r.Method == http.MethodDelete:
		delete(f.buckets[bucket], key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeS3) setDown(d bool) { f.mu.Lock(); f.down = d; f.mu.Unlock() }

func (f *fakeS3) has(bucket, key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.buckets[bucket][key]
	return ok
}

// newFake starts a fake S3 server over TLS and a Target that trusts it.
func newFake(t *testing.T) (*fakeS3, *Target) {
	f := &fakeS3{buckets: map[string]map[string][]byte{}}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	trust := filepath.Join(t.TempDir(), "ca.crt")
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(trust, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	tg, err := NewTarget(TargetConfig{Endpoint: srv.URL, AccessKey: "a", SecretKey: "b", TrustFile: trust})
	if err != nil {
		t.Fatal(err)
	}
	return f, tg
}

func TestNewTargetRefusesPlainHTTP(t *testing.T) {
	if _, err := NewTarget(TargetConfig{Endpoint: "http://storage:8333"}); err == nil {
		t.Fatal("plain http endpoint accepted")
	}
}

func TestPutWritesBackupOnlyWhenReplicated(t *testing.T) {
	ctx := context.Background()
	mf, main := newFake(t)
	bf, backup := newFake(t)
	s := &Storage{Main: main}
	s.SetBackup(backup)
	for _, tg := range []*Target{main, backup} {
		if err := tg.EnsureBucket(ctx, Bucket("o1")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Put(ctx, "o1", "a", []byte("x"), false); err != nil {
		t.Fatal(err)
	}
	if !mf.has("org-o1", "a") || bf.has("org-o1", "a") {
		t.Fatal("unreplicated put should write the main store only")
	}
	if b, err := s.Put(ctx, "o1", "b", []byte("y"), true); err != nil || b != nil {
		t.Fatal(err, b)
	}
	if !bf.has("org-o1", "b") {
		t.Fatal("replicated put should write the backup store")
	}
}

func TestGetFailsOverOnlyWhenReplicated(t *testing.T) {
	ctx := context.Background()
	mf, main := newFake(t)
	_, backup := newFake(t)
	s := &Storage{Main: main}
	s.SetBackup(backup)
	main.EnsureBucket(ctx, Bucket("o1"))
	backup.EnsureBucket(ctx, Bucket("o1"))
	s.Put(ctx, "o1", "k", []byte("data"), true)

	mf.setDown(true)
	got, err := s.Get(ctx, "o1", "k", true)
	if err != nil || string(got) != "data" {
		t.Fatalf("failover read: %q %v", got, err)
	}
	if _, err := s.Get(ctx, "o1", "k", false); err == nil {
		t.Fatal("unreplicated read should not fail over")
	}
	mf.setDown(false)
	if _, err := s.Get(ctx, "o1", "missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing object: want ErrNotFound, got %v", err)
	}
}

func TestBackfillAndSyncDelete(t *testing.T) {
	ctx := context.Background()
	_, main := newFake(t)
	bf, backup := newFake(t)
	s := &Storage{Main: main}
	s.SetBackup(backup)
	main.EnsureBucket(ctx, Bucket("o1"))
	for _, k := range []string{"a", "b", "c"} {
		s.Put(ctx, "o1", k, []byte(k), false)
	}
	if err := s.Backfill(ctx, "o1"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a", "b", "c"} {
		if !bf.has("org-o1", k) {
			t.Fatalf("backfill missed %s", k)
		}
	}
	main.Delete(ctx, Bucket("o1"), "b")
	if err := s.Sync(ctx, "o1", "b"); err != nil {
		t.Fatal(err)
	}
	if bf.has("org-o1", "b") {
		t.Fatal("sync should delete a backup copy whose original is gone")
	}
}

func TestDeletePrefix(t *testing.T) {
	ctx := context.Background()
	mf, main := newFake(t)
	bf, backup := newFake(t)
	s := &Storage{Main: main}
	s.SetBackup(backup)
	main.EnsureBucket(ctx, Bucket("o1"))
	backup.EnsureBucket(ctx, Bucket("o1"))
	for _, k := range []string{"users/u1/files/f1/0", "users/u1/files/f1/1", "users/u1/files/f2/0"} {
		s.Put(ctx, "o1", k, []byte("x"), true)
	}
	if err := s.DeletePrefix(ctx, "o1", "users/u1/files/f1/", true); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*fakeS3{mf, bf} {
		if f.has("org-o1", "users/u1/files/f1/0") || f.has("org-o1", "users/u1/files/f1/1") || !f.has("org-o1", "users/u1/files/f2/0") {
			t.Fatal("wrong objects deleted")
		}
	}
}
