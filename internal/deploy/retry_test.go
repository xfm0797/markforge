package deploy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// fastRetry 把退避压到毫秒级，避免测试真的等上几秒。
func fastRetry(t *testing.T) {
	t.Helper()
	old := defaultRetry
	defaultRetry = retryPolicy{Attempts: 4, Base: time.Millisecond, Max: 5 * time.Millisecond}
	t.Cleanup(func() { defaultRetry = old })
}

func newReqFn(url string, method string) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		return http.NewRequestWithContext(context.Background(), method, url, nil)
	}
}

func TestRetryOn429HonorsRetryAfter(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	_, body, err := doRequest(context.Background(), srv.Client(), "测试", newReqFn(srv.URL, "POST"), &logger{})
	if err != nil {
		t.Fatalf("重试后应成功，实际错误: %v", err)
	}
	if hits.Load() != 2 {
		t.Errorf("期望 2 次请求（1 次 429 + 1 次成功），实际 %d", hits.Load())
	}
	if string(body) != `{"ok":true}` {
		t.Errorf("响应体不正确: %s", body)
	}
}

func TestRetryIdempotentOn5xx(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	if _, _, err := doRequest(context.Background(), srv.Client(), "拉取", newReqFn(srv.URL, "GET"), &logger{}); err != nil {
		t.Fatalf("GET 应在两次 502 后重试成功: %v", err)
	}
	if hits.Load() != 3 {
		t.Errorf("期望 3 次请求，实际 %d", hits.Load())
	}
}

// POST 语义不幂等：服务端 5xx 时可能已经处理成功，盲目重试会重复创建部署。
func TestNoRetryForNonIdempotent5xx(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	_, _, err := doRequest(context.Background(), srv.Client(), "创建", newReqFn(srv.URL, "POST"), &logger{})
	if err == nil {
		t.Fatal("5xx 应返回错误")
	}
	if hits.Load() != 1 {
		t.Errorf("POST 的 5xx 不应重试，实际请求 %d 次", hits.Load())
	}
}

func TestNoRetryForClientError(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, _, err := doRequest(context.Background(), srv.Client(), "查询", newReqFn(srv.URL, "GET"), &logger{})
	if err == nil {
		t.Fatal("404 应返回错误")
	}
	if hits.Load() != 1 {
		t.Errorf("404 不应重试，实际请求 %d 次", hits.Load())
	}
}

func TestRetryGivesUpAfterAttempts(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, _, err := doRequest(context.Background(), srv.Client(), "查询", newReqFn(srv.URL, "GET"), &logger{})
	if err == nil {
		t.Fatal("持续 503 最终应失败")
	}
	if int(hits.Load()) != defaultRetry.Attempts {
		t.Errorf("期望尝试 %d 次，实际 %d", defaultRetry.Attempts, hits.Load())
	}
}

func TestRetryAbortsOnContextCancel(t *testing.T) {
	old := defaultRetry
	defaultRetry = retryPolicy{Attempts: 5, Base: time.Second, Max: time.Second}
	t.Cleanup(func() { defaultRetry = old })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30") // 逼出长退避
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, _, err := doRequest(ctx, srv.Client(), "查询", newReqFn(srv.URL, "GET"), &logger{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应返回 context.Canceled，实际 %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("取消后应立即返回，实际耗时 %s", d)
	}
}

func TestParseRetryAfter(t *testing.T) {
	cases := []struct {
		in    string
		want  time.Duration
		valid bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{"5", 5 * time.Second, true},
		{"-1", 0, true},
		{"abc", 0, false},
	}
	for _, c := range cases {
		got, ok := parseRetryAfter(c.in)
		if ok != c.valid || got != c.want {
			t.Errorf("parseRetryAfter(%q) = (%s,%v)，期望 (%s,%v)", c.in, got, ok, c.want, c.valid)
		}
	}
	// HTTP 日期形式
	future := time.Now().Add(3 * time.Second).UTC().Format(http.TimeFormat)
	if d, ok := parseRetryAfter(future); !ok || d > 4*time.Second || d < time.Second {
		t.Errorf("解析 HTTP 日期失败: %s, %v", d, ok)
	}
}
