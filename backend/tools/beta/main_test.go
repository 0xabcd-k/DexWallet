package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	initdata "github.com/telegram-mini-apps/init-data-golang"
)

func TestInvitedLaunch(t *testing.T) {
	const key = "isolated-test-key"
	start := launch(key)
	request := func(tester string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/?user=other&redirect=https://example.invalid", nil)
		r.Header.Set("X-Beta-Tester", tester)
		w := httptest.NewRecorder()
		start(w, r)
		return w
	}
	if request("unknown").Code != http.StatusNotFound {
		t.Fatal("unexpected account accepted")
	}
	var last string
	for range 2 {
		w := request("beta1")
		u, err := w.Result().Location()
		if err != nil || w.Code != http.StatusSeeOther || u.Host != "" || u.Path != "/wallet/app/" || u.RawQuery != "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected launch redirect")
		}
		values, err := url.ParseQuery(u.EscapedFragment())
		if err != nil || values.Get("tgWebAppData") == "" {
			t.Fatal("missing launch parameters")
		}
		raw := values.Get("tgWebAppData")
		data, err := initdata.Parse(raw)
		if err != nil || data.User.ID != testers["beta1"] || raw == last || initdata.Validate(raw, key, time.Minute) != nil {
			t.Fatal("expected fresh signed launch for the selected tester")
		}
		last = raw
	}
}
