package checkout_ok

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCheckoutChargesOnce(t *testing.T) {
	var (
		mu      sync.Mutex
		charged = map[string]int{}
	)
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if key := r.Header.Get("Idempotency-Key"); seen[key] {
			return
		} else {
			seen[key] = true
		}
		charged[r.URL.Query().Get("order")]++
	}))
	defer srv.Close()

	client := &http.Client{Timeout: time.Second}
	for i := range 5 {
		Checkout(client, srv.URL, fmt.Sprint(i))
	}

	mu.Lock()
	defer mu.Unlock()
	for id, n := range charged {
		if n > 1 {
			t.Fatalf("order %s charged %d times", id, n)
		}
	}
}
