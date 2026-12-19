package checkout

import (
	"errors"
	"net/http"
)

// Checkout charges an order, retrying when the request fails. It does not
// send an idempotency key, so a retry after a lost response charges twice.
func Checkout(c *http.Client, url, orderID string) error {
	for range 3 {
		resp, err := c.Post(url+"/charge?order="+orderID, "", nil)
		if err == nil {
			resp.Body.Close()
			return nil
		}
	}
	return errors.New("give up")
}
