package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

type deviceServer struct {
	mu       sync.Mutex
	polls    []string
	codeForm string
	replies  []string
	codeCode int
	codeBody string
}

func (s *deviceServer) handler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+deviceCodePath, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse code form: %v", err)
		}
		s.codeForm = r.PostForm.Encode()
		if s.codeCode != 0 {
			w.WriteHeader(s.codeCode)
		}
		if s.codeBody == "" {
			s.codeBody = `{"device_code":"device-secret","user_code":"ABCD-1234","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`
		}
		if _, err := fmt.Fprint(w, s.codeBody); err != nil {
			t.Errorf("write the device code: %v", err)
		}
	})
	mux.HandleFunc("POST "+deviceGrantPath, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse grant form: %v", err)
		}
		s.polls = append(s.polls, r.PostForm.Get(deviceFormGrant)+"|"+r.PostForm.Get(deviceFormCode))
		reply := `{"error":"authorization_pending"}`
		if len(s.replies) > 0 {
			reply = s.replies[0]
			s.replies = s.replies[1:]
		}
		if _, err := fmt.Fprint(w, reply); err != nil {
			t.Errorf("write the grant reply: %v", err)
		}
	})
	return mux
}

func newDeviceTestFlow(t *testing.T, server *httptest.Server) deviceFlow {
	t.Helper()
	flow := newDeviceFlow(server.Client(), server.URL)
	flow.wait = func(context.Context, time.Duration) error { return nil }
	flow.now = func() time.Time { return time.Unix(0, 0) }
	return flow
}

type fakeSignIn struct {
	run   connector.SignInRun
	links *[]string
}

func fakeSignInRun(linked bool, out *bytes.Buffer) fakeSignIn {
	var links []string
	run := connector.SignInRun{
		Text: func(key string, params map[string]any) string {
			return fmt.Sprintf("%s %v %v", key, params[deviceLinkParam], params[deviceCodeParam])
		},
		Terminal: connector.SignInTerminal{Out: out},
	}
	if linked {
		run.Link = func(link, note string) { links = append(links, link+"|"+note) }
	}
	return fakeSignIn{run: run, links: &links}
}

func TestTheDeviceSignInGivesTheTokenTheForgeGrants(t *testing.T) {
	server := &deviceServer{replies: []string{`{"error":"authorization_pending"}`, `{"access_token":"gho_granted","refresh_token":"ghr_granted","expires_in":28800}`}}
	httpServer := httptest.NewServer(server.handler(t))
	defer httpServer.Close()
	var out bytes.Buffer
	run := fakeSignInRun(false, &out).run

	grant, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
	if err != nil {
		t.Fatalf("signIn: %v", err)
	}
	if grant.Tokens == nil {
		t.Fatal("grant carries no tokens, want the renewable ones")
	}
	if got := grant.Tokens.AccessToken.Reveal(); got != "gho_granted" {
		t.Errorf("access token = %q, want the granted one", got)
	}
	if got := grant.Tokens.RefreshToken.Reveal(); got != "ghr_granted" {
		t.Errorf("refresh token = %q, want the granted one", got)
	}
	if want := time.Unix(28800, 0); !grant.Tokens.Expiry.Equal(want) {
		t.Errorf("expiry = %v, want %v", grant.Tokens.Expiry, want)
	}
	if len(grant.Secrets) != 0 {
		t.Errorf("grant stores %d secrets, want none: the tokens are the renewable state", len(grant.Secrets))
	}
	if len(server.polls) != 2 {
		t.Fatalf("polls = %d, want 2 (one pending, one granted)", len(server.polls))
	}
	if want := "urn:ietf:params:oauth:grant-type:device_code|device-secret"; server.polls[0] != want {
		t.Errorf("grant form = %q, want %q", server.polls[0], want)
	}
	if !strings.Contains(server.codeForm, "client_id="+deviceClientID) {
		t.Errorf("code request %q does not carry the public client id", server.codeForm)
	}
	if !strings.Contains(out.String(), "ABCD-1234") {
		t.Errorf("terminal output %q does not show the user code", out.String())
	}
}

func TestTheDeviceSignInShowsItsCodeThroughTheLinkWhenLinked(t *testing.T) {
	server := &deviceServer{replies: []string{`{"access_token":"gho_linked","refresh_token":"ghr_linked","expires_in":28800}`}}
	httpServer := httptest.NewServer(server.handler(t))
	defer httpServer.Close()
	var out bytes.Buffer
	sign := fakeSignInRun(true, &out)
	run, links := sign.run, sign.links

	if _, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run); err != nil {
		t.Fatalf("signIn: %v", err)
	}
	if len(*links) != 1 || !strings.HasPrefix((*links)[0], "https://github.com/login/device|") {
		t.Fatalf("links = %v, want the verification link with the code", *links)
	}
	if out.Len() != 0 {
		t.Errorf("linked sign in wrote to the terminal: %q", out.String())
	}
}

func TestTheDeviceSignInRefusesAFlowTheOperatorCannotSee(t *testing.T) {
	server := &deviceServer{}
	httpServer := httptest.NewServer(server.handler(t))
	defer httpServer.Close()
	run := connector.SignInRun{Text: func(string, map[string]any) string { return "" }}

	_, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
	if !errors.Is(err, errDeviceNoTerminal) {
		t.Fatalf("err = %v, want errDeviceNoTerminal", err)
	}
	if len(server.polls) != 0 {
		t.Errorf("polls = %d, want none before the operator can see the code", len(server.polls))
	}
}

func TestTheDeviceSignInEndsOnTheForgeVerdicts(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  error
	}{
		{name: "denied", reply: `{"error":"access_denied"}`, want: errDeviceDenied},
		{name: "expired", reply: `{"error":"expired_token"}`, want: errDeviceExpired},
		{name: "unknown", reply: `{"error":"surprise"}`, want: errDeviceRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := &deviceServer{replies: []string{tc.reply}}
			httpServer := httptest.NewServer(server.handler(t))
			defer httpServer.Close()
			var out bytes.Buffer
			run := fakeSignInRun(false, &out).run

			_, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestTheDeviceSignInIsUnavailableWhereTheForgeHasNoApp(t *testing.T) {
	for _, reply := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "not found", status: http.StatusNotFound, body: `{}`},
		{name: "incorrect credentials", status: http.StatusBadRequest, body: `{"error":"incorrect_client_credentials"}`},
		{name: "flow disabled", status: http.StatusBadRequest, body: `{"error":"device_flow_disabled"}`},
	} {
		t.Run(reply.name, func(t *testing.T) {
			server := &deviceServer{codeCode: reply.status, codeBody: reply.body}
			httpServer := httptest.NewServer(server.handler(t))
			defer httpServer.Close()
			var out bytes.Buffer
			run := fakeSignInRun(false, &out).run

			_, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
			if !errors.Is(err, errDeviceUnavailable) {
				t.Fatalf("err = %v, want errDeviceUnavailable", err)
			}
		})
	}
}

func TestTheDeviceSignInNeverEchoesTheForgeAnswerInAnError(t *testing.T) {
	server := &deviceServer{codeCode: http.StatusInternalServerError, codeBody: `{"device_code":"","user_code":"","access_token":"gho_leaked"}`}
	httpServer := httptest.NewServer(server.handler(t))
	defer httpServer.Close()
	var out bytes.Buffer
	run := fakeSignInRun(false, &out).run

	_, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
	if err == nil || strings.Contains(err.Error(), "gho_leaked") {
		t.Fatalf("err = %v, want a refusal that does not carry the answer", err)
	}
}

func TestTheDeviceSignInRefusesATokenThatCannotBeRenewed(t *testing.T) {
	for _, reply := range []string{
		`{"access_token":"gho_once"}`,
		`{"access_token":"gho_once","refresh_token":"ghr_once"}`,
		`{"access_token":"gho_once","expires_in":28800}`,
	} {
		server := &deviceServer{replies: []string{reply}}
		httpServer := httptest.NewServer(server.handler(t))
		var out bytes.Buffer
		run := fakeSignInRun(false, &out).run

		grant, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
		httpServer.Close()
		if !errors.Is(err, errDeviceNoRenewal) {
			t.Fatalf("reply %s: err = %v, want errDeviceNoRenewal", reply, err)
		}
		if grant.Tokens != nil || strings.Contains(err.Error(), "gho_once") {
			t.Errorf("reply %s: refusal carries the token: grant %+v, err %v", reply, grant, err)
		}
	}
}

func TestForgeBaseFollowsTheHostSetting(t *testing.T) {
	cases := []struct {
		name    string
		host    string
		want    string
		refused bool
	}{
		{"unset host is github.com", "", "https://github.com", false},
		{"enterprise host with its port", "forge.example.com:8443", "https://forge.example.com:8443", false},
		{"case is folded", "GitHub.com", "https://github.com", false},
		{"port 443 is the same host", "github.com:443", "https://github.com", false},
		{"scheme refused", "http://github.com", "", true},
		{"trailing dot refused", "github.com.", "", true},
		{"userinfo refused", "user@github.com", "", true},
		{"homograph refused", "gıthub.com", "", true},
	}
	for _, tc := range cases {
		settings := contracts.PluginConfig{Settings: map[string]string{settingHost: tc.host}}
		base, err := forgeBase(settings)
		if tc.refused {
			if !errors.Is(err, contracts.ErrInvalidForgeHost) {
				t.Errorf("%s: err = %v, want ErrInvalidForgeHost", tc.name, err)
			}
			continue
		}
		if err != nil || base != tc.want {
			t.Errorf("%s: base = %q, err = %v, want %q", tc.name, base, err, tc.want)
		}
	}
}

func TestTheDeviceSignInRunsAgainstTheHostOfItsSetting(t *testing.T) {
	server := &deviceServer{replies: []string{`{"access_token":"gho_enterprise","refresh_token":"ghr_enterprise","expires_in":28800}`}}
	httpServer := httptest.NewTLSServer(server.handler(t))
	defer httpServer.Close()
	host := strings.TrimPrefix(httpServer.URL, "https://")
	base, err := forgeBase(contracts.PluginConfig{Settings: map[string]string{settingHost: host}})
	if err != nil {
		t.Fatalf("forgeBase: %v", err)
	}
	var out bytes.Buffer
	run := fakeSignInRun(false, &out).run

	flow := newDeviceFlow(httpServer.Client(), base)
	flow.wait = func(context.Context, time.Duration) error { return nil }
	flow.now = func() time.Time { return time.Unix(0, 0) }
	grant, err := flow.signIn(t.Context(), run)
	if err != nil {
		t.Fatalf("signIn: %v", err)
	}
	if grant.Tokens == nil || grant.Tokens.AccessToken.Reveal() != "gho_enterprise" {
		t.Fatalf("grant = %+v, want the enterprise token", grant)
	}
	if len(server.polls) != 1 {
		t.Errorf("polls = %d, want 1 on the enterprise host", len(server.polls))
	}
}

func TestTheConnectionRenewsAtTheForgeOfItsHost(t *testing.T) {
	kind := connectionKind()
	if !kind.RenewsTokens() {
		t.Fatal("the connection does not renew its tokens")
	}
	if kind.Renewal.TokenURL != deviceBase+deviceGrantPath || kind.Renewal.ClientID != deviceClientID {
		t.Errorf("renewal = %+v, want the grant path of the device flow", kind.Renewal)
	}
	if kind.HostSetting != settingHost {
		t.Errorf("host setting = %q, want %q", kind.HostSetting, settingHost)
	}
	for _, setting := range kind.Settings {
		if setting.Secret {
			t.Errorf("setting %q is secret: the tokens belong to the host, not to the settings", setting.Key)
		}
	}
}
