package adminauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// proxyAuth is a production Auth resolved from the environment, as the
// server builds it, with ADMIN_TRUSTED_PROXIES set to trusted.
func proxyAuth(t *testing.T, trusted string) *Auth {
	t.Helper()
	cfg, err := ResolveConfig(map[string]string{"ADMIN_PASSWORD": "synthetic-admin-password", "ADMIN_TRUSTED_PROXIES": trusted})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	cfg.Now = func() time.Time { return now }
	auth, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

// proxiedLogin posts password from peer (host:port) with the given
// X-Forwarded-For values and returns the status.
func proxiedLogin(auth *Auth, peer, password string, forwarded ...string) int {
	r := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"password":"`+password+`"}`))
	r.RemoteAddr = peer
	for _, value := range forwarded {
		r.Header.Add("X-Forwarded-For", value)
	}
	rec := httptest.NewRecorder()
	auth.Login(rec, r)
	return rec.Code
}

func TestFailuresBehindATrustedProxyStayWithTheirClient(t *testing.T) {
	auth := proxyAuth(t, "192.0.2.0/28, 192.0.2.10")
	// Strangers' failures arrive through the proxy and lock only themselves.
	for i := range 6 {
		want := http.StatusUnauthorized
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		if got := proxiedLogin(auth, "192.0.2.2:5000", "wrong", "198.51.100.7"); got != want {
			t.Fatalf("stranger attempt %d = %d, want %d", i+1, got, want)
		}
	}
	if got := proxiedLogin(auth, "192.0.2.2:5000", "synthetic-admin-password", "203.0.113.5"); got != http.StatusOK {
		t.Fatalf("the operator behind the same proxy = %d", got)
	}
	// A chain of trusted proxies is walked from the right.
	if got := proxiedLogin(auth, "192.0.2.10:5000", "synthetic-admin-password", "203.0.113.6, 192.0.2.3"); got != http.StatusOK {
		t.Fatalf("the operator behind two proxies = %d", got)
	}
}

func TestForgedForwardedAddressesNeverEscapeTheLimit(t *testing.T) {
	auth := proxyAuth(t, "192.0.2.0/28")
	// Through the proxy, a client's own X-Forwarded-For sits left of the
	// address the proxy appends, so rotating it changes nothing.
	for i := range 6 {
		want := http.StatusUnauthorized
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		forged := "203.0.113." + string(rune('1'+i))
		if got := proxiedLogin(auth, "192.0.2.2:5000", "wrong", forged, "198.51.100.7"); got != want {
			t.Fatalf("forged attempt %d = %d, want %d", i+1, got, want)
		}
	}
	// A client that reaches the server directly is its own address, whatever
	// it forwards.
	for i := range 6 {
		want := http.StatusUnauthorized
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		forged := "203.0.113." + string(rune('1'+i))
		if got := proxiedLogin(auth, "198.51.100.8:5000", "wrong", forged); got != want {
			t.Fatalf("direct attempt %d = %d, want %d", i+1, got, want)
		}
	}
	// Without the setting, forwarded addresses never count.
	plain, _ := testAuth(t, "production", "synthetic-admin-password")
	for i := range 6 {
		want := http.StatusUnauthorized
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		forged := "203.0.113." + string(rune('1'+i))
		if got := proxiedLogin(plain, "192.0.2.2:5000", "wrong", forged); got != want {
			t.Fatalf("untrusted attempt %d = %d, want %d", i+1, got, want)
		}
	}
	// An entry the proxy did not write cleanly falls back to the proxy.
	odd := proxyAuth(t, "192.0.2.0/28")
	for range 5 {
		proxiedLogin(odd, "192.0.2.2:5000", "wrong", "not-an-address")
	}
	if got := proxiedLogin(odd, "192.0.2.2:5000", "wrong", "garbage"); got != http.StatusTooManyRequests {
		t.Fatalf("malformed entries escaped the proxy's bucket = %d", got)
	}
}

func TestIPv6ClientsShareTheirSlash64(t *testing.T) {
	auth, _ := testAuth(t, "production", "synthetic-admin-password")
	for i := range 5 {
		peer := "[2001:db8:1:2::" + string(rune('a'+i)) + "]:5000"
		if got := proxiedLogin(auth, peer, "wrong"); got != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, got)
		}
	}
	if got := proxiedLogin(auth, "[2001:db8:1:2:ffff:ffff:ffff:ffff]:5000", "synthetic-admin-password"); got != http.StatusTooManyRequests {
		t.Fatalf("another address in the same /64 = %d", got)
	}
	if got := proxiedLogin(auth, "[2001:db8:1:3::1]:5000", "synthetic-admin-password"); got != http.StatusOK {
		t.Fatalf("the next /64 = %d", got)
	}
	// Forwarded IPv6 addresses are bucketed the same way.
	proxied := proxyAuth(t, "fd00::/8")
	for i := range 5 {
		proxiedLogin(proxied, "[fd00::2]:5000", "wrong", "2001:db8:9:9::"+string(rune('a'+i)))
	}
	if got := proxiedLogin(proxied, "[fd00::2]:5000", "synthetic-admin-password", "[2001:db8:9:9::1]:7000"); got != http.StatusTooManyRequests {
		t.Fatalf("a forwarded address in the same /64 = %d", got)
	}
	if got := proxiedLogin(proxied, "[fd00::2]:5000", "synthetic-admin-password", "2001:db8:9:a::1"); got != http.StatusOK {
		t.Fatalf("a forwarded address in the next /64 = %d", got)
	}
}

func TestVerifyChangeKeysOnTheForwardedClient(t *testing.T) {
	auth := proxyAuth(t, "192.0.2.0/28")
	request := func(client string) *http.Request {
		r := changeRequest("192.0.2.2")
		r.Header.Set("X-Forwarded-For", client)
		return r
	}
	for range 5 {
		_ = auth.VerifyChange(request("198.51.100.7"), "wrong-password", "", false)
	}
	if err := auth.VerifyChange(request("198.51.100.7"), "synthetic-admin-password", "", false); err != ErrTooManyAttempts {
		t.Fatalf("the failing client = %v", err)
	}
	if err := auth.VerifyChange(request("203.0.113.5"), "synthetic-admin-password", "", false); err != nil {
		t.Fatalf("the operator behind the same proxy = %v", err)
	}
}

func TestTrustedProxiesSetting(t *testing.T) {
	for _, value := range []string{"", "   ", "192.0.2.1", "192.0.2.0/28,192.0.2.10", " 198.51.100.0/24  fd00::/8 ", "::1, 192.0.2.4"} {
		if _, err := ResolveConfig(map[string]string{"ADMIN_PASSWORD": "synthetic-admin-password", "ADMIN_TRUSTED_PROXIES": value}); err != nil {
			t.Fatalf("%q refused: %v", value, err)
		}
	}
	for _, value := range []string{"proxy.example.invalid", "192.0.2.0/33", "192.0.2.1:80", ",", "fe80::1%eth0", "*"} {
		if _, err := ResolveConfig(map[string]string{"ADMIN_PASSWORD": "synthetic-admin-password", "ADMIN_TRUSTED_PROXIES": value}); err != ErrTrustedProxies {
			t.Fatalf("%q accepted: %v", value, err)
		}
	}
}
