// SPDX-License-Identifier: MIT
//
// Xiaomi cloud auth hardening parity with go2rtc 485b8cd (#2450/#2582).

package xiaomi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func authTestClient(server *httptest.Server) *http.Client {
	c := server.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func setAuthCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "userId", Value: "uid-1"})
	http.SetCookie(w, &http.Cookie{Name: "cUserId", Value: "cuid-1"})
	http.SetCookie(w, &http.Cookie{Name: "serviceToken", Value: "svc-token"})
	http.SetCookie(w, &http.Cookie{Name: "passToken", Value: "pass-token"})
	w.Header().Set("Extension-Pragma", `{"ssecurity":"c2VjcmV0"}`)
}

func TestCloudFinishAuthNon200(t *testing.T) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	c := &Cloud{client: authTestClient(ts)}
	err := c.finishAuth(ts.URL, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "500")
}

func TestCloudFinishAuthMissingCredentials(t *testing.T) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "userId", Value: "uid-1"})
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	c := &Cloud{client: authTestClient(ts)}
	err := c.finishAuth(ts.URL, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "missing")
	require.False(t, c.hasServiceToken())
}

func TestCloudFinishAuthFollowsSkipURLOnce(t *testing.T) {
	t.Helper()
	var hits int
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/skip" {
			setAuthCookies(w)
			return
		}
		skip := "http://" + r.Host + "/skip"
		w.Header().Set("Location", skip)
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"skipUrl":%q}`, skip)
	}))
	defer ts.Close()

	c := &Cloud{client: authTestClient(ts)}
	require.NoError(t, c.finishAuth(ts.URL+"/confirm?skipUrl="+url.QueryEscape(ts.URL+"/skip"), true))
	require.Equal(t, 2, hits, "skipUrl must be followed exactly once")
	require.Equal(t, "uid-1", c.userID)
	require.Equal(t, "pass-token", c.passToken)
	require.Contains(t, c.cookies, "serviceToken=svc-token")
	require.True(t, c.hasServiceToken())
}

func TestAuthFlagWhitelist(t *testing.T) {
	t.Helper()
	require.True(t, validAuthFlag("4"))
	require.True(t, validAuthFlag("8"))
	require.False(t, validAuthFlag(""))
	require.False(t, validAuthFlag("16"))
}

func TestLoginWithVerifyEscapesTicket(t *testing.T) {
	t.Helper()
	var gotTicket string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTicket = r.URL.Query().Get("ticket")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "&&&START&&&{\"code\":0}")
	}))
	defer ts.Close()

	client := authTestClient(ts)
	client.Transport = rewriteAccountHost{base: ts.URL, rt: ts.Client().Transport}
	c := &Cloud{client: client, auth: map[string]string{"flag": "4", "identity_session": "sess"}}
	_ = c.loginWithVerify("a+b/c=d")
	require.Equal(t, "a+b/c=d", gotTicket, "ticket must be URL-escaped on the wire")
}

type rewriteAccountHost struct {
	base string
	rt   http.RoundTripper
}

func (rw rewriteAccountHost) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(rw.base)
	r2 := r.Clone(r.Context())
	r2.URL.Scheme = u.Scheme
	r2.URL.Host = u.Host
	r2.Host = u.Host
	return rw.rt.RoundTrip(r2)
}
