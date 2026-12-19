package checkout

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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		charged[r.URL.Query().Get("order")]++
		mu.Unlock()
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
