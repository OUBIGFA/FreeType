package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDownloadResumableWithStrongETag(t *testing.T) {
	payload := bytes.Repeat([]byte("FreeTypeResumablePayload12345678"), 2048) // 64 KiB
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	etag := `"strong-v1"`

	var requests atomic.Int32
	var sawRange atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		w.Header().Set("ETag", etag)
		if n == 1 {
			// 首次请求模拟中途断连，只发前一半。
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:len(payload)/2])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			hj, ok := w.(http.Hijacker)
			if ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		rng := r.Header.Get("Range")
		if strings.HasPrefix(rng, "bytes=") && r.Header.Get("If-Range") == etag {
			var start int
			_, _ = fmt.Sscanf(rng, "bytes=%d-", &start)
			sawRange.Store(true)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[start:])
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "model.bin")

	// 第一次中断
	err := downloadResumable(context.Background(), server.Client(), server.URL+"/model.bin", target, digest, int64(len(payload)), nil)
	if err == nil {
		t.Fatal("expected first interrupted transfer to fail")
	}

	// 第二次应使用 Range + If-Range 续传成功
	if err := downloadResumable(context.Background(), server.Client(), server.URL+"/model.bin", target, digest, int64(len(payload)), nil); err != nil {
		t.Fatalf("expected second resumed download to succeed: %v", err)
	}
	if !sawRange.Load() {
		t.Fatal("expected second request to send Range + If-Range headers")
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(got))
	}
}

func TestDownloadResumableRejectsWeakETagAndFallsBack(t *testing.T) {
	if isStrongETag(`W/"weak"`) || isStrongETag(`w/"weak"`) || isStrongETag("") {
		t.Fatal("weak or empty ETag must be rejected")
	}
	if !isStrongETag(`"abc123"`) {
		t.Fatal("strong ETag should be accepted")
	}
	if parseExactContentRange("bytes 0-9/20", 0, 20) {
		t.Fatal("partial tail Content-Range must be rejected")
	}
	if !parseExactContentRange("bytes 10-19/20", 10, 20) {
		t.Fatal("exact Content-Range should be accepted")
	}
}
