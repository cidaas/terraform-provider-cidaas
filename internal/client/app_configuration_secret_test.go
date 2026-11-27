package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeSecretAppSrv mimics the app-srv parts that matter for client secrets:
//   - POST /apps generates a secret for secret-based methods only when generateOnCreate is set
//     (app-srv v2.11.0+); otherwise it rejects them with APP10015 like older versions.
//   - PUT never generates a secret and keeps the stored (read-only) client_secrets.
//   - POST /apps/{id}/secrets generates the first secret; DELETE removes one.
type fakeSecretAppSrv struct {
	mu                sync.Mutex
	generateOnCreate  bool
	keepSupplied      bool // app-srv v2.14.0+: keep client_secrets sent on create
	failPutWithSecret bool // simulate an unrelated PUT failure once the app has a secret
	apps              map[string]map[string]any
	calls             []string
	next              int
}

func newFakeSecretAppSrv(t *testing.T, generateOnCreate bool) (*fakeSecretAppSrv, *AppConfigurationService) {
	t.Helper()
	f := &fakeSecretAppSrv{generateOnCreate: generateOnCreate, apps: map[string]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, NewAppConfigurationService(Config{BaseURL: srv.URL, AccessToken: "tok"})
}

func authMethodOf(app map[string]any) string {
	cac, _ := app["client_auth_config"].(map[string]any)
	m, _ := cac["token_endpoint_auth_method"].(string)
	return m
}

func (f *fakeSecretAppSrv) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	respond := func(status int, data any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": status < 300, "status": status, "data": data})
	}
	missingSecret := func(app map[string]any) bool {
		secrets, _ := app["client_secrets"].([]any)
		if RequiresClientSecret(authMethodOf(app)) && len(secrets) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "status": 400, "error": map[string]any{
				"code": "APP10015", "error": fmt.Sprintf("token_endpoint_auth_method %q requires at least one client secret", authMethodOf(app)),
			}})
			return true
		}
		return false
	}
	newSecret := func() map[string]any {
		f.next++
		return map[string]any{"secret_id": fmt.Sprintf("sid-%d", f.next), "client_secret": fmt.Sprintf("secret-%d", f.next)}
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/app-srv/apps"), "/"), "/")
	id := parts[0]

	switch {
	case r.Method == http.MethodPost && id == "":
		if !f.keepSupplied {
			delete(body, "client_secrets") // read-only before v2.14.0
		}
		if supplied, _ := body["client_secrets"].([]any); len(supplied) > 0 {
			supplied[0].(map[string]any)["secret_id"] = "sid-own"
		} else if RequiresClientSecret(authMethodOf(body)) && f.generateOnCreate {
			body["client_secrets"] = []any{newSecret()}
		}
		if missingSecret(body) {
			return
		}
		f.next++
		id = fmt.Sprintf("app-%d", f.next)
		body["client_id"] = id
		f.apps[id] = body
		respond(http.StatusOK, body)
	case r.Method == http.MethodGet && len(parts) == 1:
		respond(http.StatusOK, f.apps[id])
	case r.Method == http.MethodPut && len(parts) == 1:
		body["client_secrets"] = f.apps[id]["client_secrets"]
		if missingSecret(body) {
			return
		}
		if secrets, _ := body["client_secrets"].([]any); f.failPutWithSecret && len(secrets) > 0 {
			respond(http.StatusInternalServerError, nil)
			return
		}
		f.apps[id] = body
		respond(http.StatusOK, body)
	case r.Method == http.MethodDelete && len(parts) == 1:
		delete(f.apps, id)
		respond(http.StatusOK, true)
	case r.Method == http.MethodPost && len(parts) == 2 && parts[1] == "secrets":
		if secrets, _ := f.apps[id]["client_secrets"].([]any); len(secrets) > 0 {
			respond(http.StatusConflict, nil)
			return
		}
		s := newSecret()
		f.apps[id]["client_secrets"] = []any{s}
		respond(http.StatusCreated, s)
	case r.Method == http.MethodDelete && len(parts) == 3 && parts[1] == "secrets":
		secrets, _ := f.apps[id]["client_secrets"].([]any)
		kept := []any{}
		for _, s := range secrets {
			if s.(map[string]any)["secret_id"] != parts[2] {
				kept = append(kept, s)
			}
		}
		f.apps[id]["client_secrets"] = kept
		respond(http.StatusAccepted, nil) // app-srv DeleteSecret answers 202
	default:
		respond(http.StatusNotFound, nil)
	}
}

func (f *fakeSecretAppSrv) callLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ", ")
}

func confidentialModel(method string) AppConfigurationModel {
	return AppConfigurationModel{
		ClientName:       "web",
		ClientType:       "REGULAR_WEB",
		ClientAuthConfig: &AuthConfig{TokenEndpointAuthMethod: method},
	}
}

func TestRequiresClientSecret(t *testing.T) {
	t.Parallel()
	for method, want := range map[string]bool{
		"": true, "client_secret_basic": true, "client_secret_post": true, "client_secret_jwt": true,
		"none": false, "private_key_jwt": false, "tls_client_auth": false, "self_signed_tls_client_auth": false,
	} {
		if got := RequiresClientSecret(method); got != want {
			t.Errorf("RequiresClientSecret(%q) = %v, want %v", method, got, want)
		}
	}
}

func TestAppConfigurationCreate_ServerGeneratesSecret(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true)
	out, err := svc.Create(context.Background(), confidentialModel("client_secret_post"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Data.CurrentSecret() == "" {
		t.Fatal("expected the generated secret in the create response")
	}
	if got := f.callLog(); got != "POST /app-srv/apps/" {
		t.Fatalf("calls = %s, want a single POST (no fallback)", got)
	}
}

func TestAppConfigurationCreate_FallbackWhenServerRequiresSecret(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, false)
	out, err := svc.Create(context.Background(), confidentialModel("client_secret_post"))
	if err != nil {
		t.Fatal(err)
	}
	if got := tokenEndpointAuthMethod(out.Data); got != "client_secret_post" {
		t.Fatalf("auth method = %q, want client_secret_post", got)
	}
	if out.Data.CurrentSecret() == "" {
		t.Fatal("expected a generated client secret")
	}
	want := "POST /app-srv/apps/, POST /app-srv/apps/, GET /app-srv/apps/app-1, PUT /app-srv/apps/app-1, " +
		"POST /app-srv/apps/app-1/secrets, PUT /app-srv/apps/app-1"
	if got := f.callLog(); got != want {
		t.Fatalf("calls =\n %s\nwant\n %s", got, want)
	}
}

func TestAppConfigurationCreate_FallbackDeletesAppOnFailure(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, false)
	f.failPutWithSecret = true
	_, err := svc.Create(context.Background(), confidentialModel("client_secret_basic"))
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(f.apps) != 0 {
		t.Fatalf("half-created app must be deleted, apps = %v", f.apps)
	}
	if !strings.HasSuffix(f.callLog(), "DELETE /app-srv/apps/app-1") {
		t.Fatalf("calls = %s, want the app deleted last", f.callLog())
	}
}

func TestAppConfigurationCreate_NoFallbackForOtherMethods(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, false)
	// A public client never needs a secret, so the fallback must not run.
	if _, err := svc.Create(context.Background(), confidentialModel("none")); err != nil {
		t.Fatal(err)
	}
	if got := f.callLog(); got != "POST /app-srv/apps/" {
		t.Fatalf("calls = %s, want a single POST", got)
	}
}

func TestAppConfigurationUpdate_GeneratesSecretWhenSwitchingToConfidential(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true)
	created, err := svc.Create(context.Background(), confidentialModel("none"))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Data.ClientID
	model := confidentialModel("client_secret_post")
	model.ClientID = id
	out, err := svc.Update(context.Background(), id, model)
	if err != nil {
		t.Fatal(err)
	}
	if tokenEndpointAuthMethod(out.Data) != "client_secret_post" || out.Data.CurrentSecret() == "" {
		t.Fatalf("got method %q secret %q", tokenEndpointAuthMethod(out.Data), out.Data.CurrentSecret())
	}
	if !strings.Contains(f.callLog(), "POST /app-srv/apps/"+id+"/secrets") {
		t.Fatalf("calls = %s, want a secret POST", f.callLog())
	}
}

func TestAppConfigurationUpdate_RemovesGeneratedSecretWhenRetryFails(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true)
	created, err := svc.Create(context.Background(), confidentialModel("none"))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Data.ClientID
	f.failPutWithSecret = true
	if _, err := svc.Update(context.Background(), id, confidentialModel("client_secret_post")); err == nil {
		t.Fatal("expected an error")
	}
	if secrets, _ := f.apps[id]["client_secrets"].([]any); len(secrets) != 0 {
		t.Fatalf("generated secret must be removed, got %v", secrets)
	}
	if authMethodOf(f.apps[id]) != "none" {
		t.Fatalf("app must stay unchanged, method = %q", authMethodOf(f.apps[id]))
	}
}

func TestAppConfigurationUpdate_NoSecretCallWhenPutSucceeds(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true)
	created, err := svc.Create(context.Background(), confidentialModel("client_secret_post"))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Data.ClientID
	model := confidentialModel("client_secret_basic")
	if _, err := svc.Update(context.Background(), id, model); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.callLog(), "/secrets") {
		t.Fatalf("calls = %s, an app that already has a secret must not get another one", f.callLog())
	}
}

func ownSecretModel() AppConfigurationModel {
	m := confidentialModel("client_secret_post")
	m.ClientSecrets = []ClientSecretData{{ClientSecret: "own-secret"}}
	return m
}

func TestAppConfigurationCreate_KeepsSuppliedSecret(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true)
	f.keepSupplied = true
	out, err := svc.Create(context.Background(), ownSecretModel())
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Data.CurrentSecret(); got != "own-secret" {
		t.Fatalf("secret = %q, want own-secret", got)
	}
	if got := f.callLog(); got != "POST /app-srv/apps/" {
		t.Fatalf("calls = %s, want a single POST", got)
	}
}

func TestAppConfigurationCreate_SuppliedSecretReplacedDeletesApp(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, true) // v2.11–v2.13: generates, ignores the supplied secret
	_, err := svc.Create(context.Background(), ownSecretModel())
	if err == nil || !strings.Contains(err.Error(), "did not keep the supplied client_secret") {
		t.Fatalf("err = %v", err)
	}
	if len(f.apps) != 0 || f.callLog() != "POST /app-srv/apps/, DELETE /app-srv/apps/app-2" {
		t.Fatalf("app must be deleted: apps=%v calls=%s", f.apps, f.callLog())
	}
}

func TestAppConfigurationCreate_SuppliedSecretNoGeneratedFallback(t *testing.T) {
	t.Parallel()
	f, svc := newFakeSecretAppSrv(t, false) // before v2.11: rejects with APP10015
	_, err := svc.Create(context.Background(), ownSecretModel())
	if err == nil || !strings.Contains(err.Error(), "needs app-srv v2.14.0 or later") {
		t.Fatalf("err = %v", err)
	}
	if got := f.callLog(); got != "POST /app-srv/apps/" {
		t.Fatalf("no fallback create expected, calls = %s", got)
	}
}

func TestIsMissingClientSecretError(t *testing.T) {
	t.Parallel()
	for msg, want := range map[string]bool{
		`unexpected status 400: {"error":"token_endpoint_auth_method \"client_secret_post\" requires at least one client secret","code":"APP10015"}`: true,
		`unexpected status 400: {"error":"rule registry required sub-document missing: app.client_secrets","code":"APP10015"}`:                       true,
		`unexpected status 400: {"error":"rule registry required sub-document missing: app.redirect_uris","code":"APP10015"}`:                        false,
		`unexpected status 409: conflict`: false,
	} {
		if got := IsMissingClientSecretError(fmt.Errorf("%s", msg)); got != want {
			t.Errorf("IsMissingClientSecretError(%s) = %v, want %v", msg, got, want)
		}
	}
	if IsMissingClientSecretError(nil) {
		t.Error("nil must not match")
	}
}
