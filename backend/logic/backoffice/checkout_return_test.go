package backoffice

import "testing"

func TestCheckoutReturnTargets(t *testing.T) {
	for _, raw := range []string{"https://shop.example", "https://shop.example/", "https://pay.shop.example/orders/thank-you.html"} {
		if !validCheckoutTarget(raw) {
			t.Error("rejected", raw)
		}
	}
	for _, raw := range []string{"http://shop.example/", "https://localhost/", "https://shop.localhost/", "https://shop.local/", "https://127.0.0.1/", "https://[::1]", "https://shop.example:443", "https://a@shop.example/", "https://shop.example/?next=x", "https://shop.example/x#y", "https://shop.example//other", "https://shop.example/a/../admin", "https://shop.example/%2e%2e/admin", "https://shop.example/%2fredir", "https://shop.example\\@else.example"} {
		if validCheckoutTarget(raw) {
			t.Error("accepted", raw)
		}
	}
}
