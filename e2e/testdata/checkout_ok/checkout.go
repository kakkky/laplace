package checkout_ok

import (
	"errors"
	"net/http"
)

// Checkout retries with an idempotency key, so the server charges an order
// at most once however many times the request is sent.
func Checkout(c *http.Client, url, orderID string) error {
	for range 3 {
		req, _ := http.NewRequest(http.MethodPost, url+"/charge?order="+orderID, nil)
		req.Header.Set("Idempotency-Key", orderID)
		resp, err := c.Do(req)
		if err == nil {
			resp.Body.Close()
			return nil
		}
	}
	return errors.New("give up")
}
