package app

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestMaxInflightMiddleware 在途上限：两个在途请求占满后，第三个请求立即
// 503（Retry-After: 5）；前两个完成后恢复放行。
func TestMaxInflightMiddleware(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
	})
	h := maxInflightMiddleware(2, next)

	do := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
		h.ServeHTTP(w, req)
		return w
	}

	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = do()
		}(i)
	}
	// 等前两个进入 next（说明中间件已放行两条在途）
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("等待在途请求超时")
		}
	}
	// 第三个请求应被上限拦截
	w := do()
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("第 3 个请求应 503，实际 %d", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After 应为 5，实际 %q", got)
	}

	close(release)
	wg.Wait()
	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("在途请求 %d 应 200，实际 %d", i+1, rec.Code)
		}
	}
}
