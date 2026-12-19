package httpwrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientAddressBehindProxy(t *testing.T) {
	for _, tc := range []struct{ trusted, peer, header, want string }{
		{"", "127.0.0.1:3000", "192.0.2.1", "127.0.0.1:3000"},
		{"127.0.0.1", "192.0.2.8:3000", "192.0.2.1", "192.0.2.8:3000"},
		{"127.0.0.1", "127.0.0.1:3000", "bad", "127.0.0.1:3000"},
		{"127.0.0.1", "127.0.0.1:3000", "192.0.2.1", "192.0.2.1:0"},
		{"127.0.0.1", "127.0.0.1:3000", "2001:db8::7", "[2001:db8::7]:0"},
	} {
		r := httptest.NewRequest("GET", "/healthz", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Real-IP", tc.header)
		handler := Middleware(nil, nil, nil, tc.trusted)(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			if req.RemoteAddr != tc.want {
				t.Errorf("peer %s via %q: received %s, want %s", tc.peer, tc.trusted, req.RemoteAddr, tc.want)
			}
		}))
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}
}
