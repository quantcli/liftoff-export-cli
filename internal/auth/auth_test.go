package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// useTestServer points ResolveAPIBase at a local server for one test. The
// resolver memoises, so both the once and the cached value are reset.
func useTestServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Setenv(apiBaseEnvVar, srv.URL)

	resolveOnce = sync.Once{}
	resolved = ""
	t.Cleanup(func() {
		resolveOnce = sync.Once{}
		resolved = ""
	})
}

// A Sign in with Apple login posts provider=apple with the identity token and
// saves the returned token pair, just like the password path.
func TestLoginWithApple_SendsIdentityTokenAndSavesTokens(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var gotPath string
	var gotPayload map[string]any
	useTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var batch map[string]struct {
			JSON map[string]any `json:"json"`
		}
		_ = json.Unmarshal(body, &batch)
		gotPayload = batch["0"].JSON

		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"result":{"data":{"json":{`+
			`"accessToken":"at","refreshToken":"rt",`+
			`"accessTokenExpiresAt":"2099-01-02T15:04:05Z"}}}}]`)
	})

	if err := LoginWithApple("apple-jwt"); err != nil {
		t.Fatalf("LoginWithApple: %v", err)
	}
	if gotPath != "/api/trpc/user.signIn" {
		t.Errorf("posted to %q, want /api/trpc/user.signIn", gotPath)
	}
	if gotPayload["provider"] != "apple" {
		t.Errorf("provider = %v, want apple", gotPayload["provider"])
	}
	if gotPayload["appleIdentityToken"] != "apple-jwt" {
		t.Errorf("appleIdentityToken = %v, want the supplied token", gotPayload["appleIdentityToken"])
	}

	store, err := Load()
	if err != nil {
		t.Fatalf("token file should be readable after login: %v", err)
	}
	if store.AccessToken != "at" || store.RefreshToken != "rt" {
		t.Errorf("token file did not round-trip the login response: %+v", store)
	}
}

// The server's rejection reason reaches the user instead of a generic error.
func TestLoginWithApple_ServerRejectsToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"error":{"json":{"message":"Invalid Apple token"}}}]`)
	})

	err := LoginWithApple("bad-token")
	if err == nil {
		t.Fatal("expected an error for a rejected Apple token")
	}
	if !strings.Contains(err.Error(), "Invalid Apple token") {
		t.Errorf("error should carry the server message, got: %v", err)
	}
}

// The password path still sends the gymbros provider, so the Apple change did
// not disturb it.
func TestLogin_SendsGymbrosProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var gotPayload map[string]any
	useTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var batch map[string]struct {
			JSON map[string]any `json:"json"`
		}
		_ = json.Unmarshal(body, &batch)
		gotPayload = batch["0"].JSON

		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"result":{"data":{"json":{`+
			`"accessToken":"at","refreshToken":"rt",`+
			`"accessTokenExpiresAt":"2099-01-02T15:04:05Z"}}}}]`)
	})

	if err := Login("me@example.com", "secret"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if gotPayload["provider"] != "gymbros" {
		t.Errorf("provider = %v, want gymbros", gotPayload["provider"])
	}
	if gotPayload["usernameOrEmail"] != "me@example.com" || gotPayload["password"] != "secret" {
		t.Errorf("unexpected password payload: %+v", gotPayload)
	}
}
