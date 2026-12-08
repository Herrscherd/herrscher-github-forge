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
	run   contracts.SignInRun
	links *[]string
}

func fakeSignInRun(linked bool, out *bytes.Buffer) fakeSignIn {
	var links []string
	run := contracts.SignInRun{
		Text: func(key string, params map[string]any) string {
			return fmt.Sprintf("%s %v %v", key, params[deviceLinkParam], params[deviceCodeParam])
		},
		Terminal: contracts.SignInTerminal{Out: out},
	}
	if linked {
		run.Link = func(link, note string) { links = append(links, link+"|"+note) }
	}
	return fakeSignIn{run: run, links: &links}
}

func TestTheDeviceSignInGivesTheTokenTheForgeGrants(t *testing.T) {
	server := &deviceServer{replies: []string{`{"error":"authorization_pending"}`, `{"access_token":"gho_granted"}`}}
	httpServer := httptest.NewServer(server.handler(t))
	defer httpServer.Close()
	var out bytes.Buffer
	run := fakeSignInRun(false, &out).run

	secrets, err := newDeviceTestFlow(t, httpServer).signIn(t.Context(), run)
	if err != nil {
		t.Fatalf("signIn: %v", err)
	}
	if got := secrets[settingToken].Reveal(); got != "gho_granted" {
		t.Errorf("token = %q, want the granted one", got)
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
	server := &deviceServer{replies: []string{`{"access_token":"gho_linked"}`}}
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
	run := contracts.SignInRun{Text: func(string, map[string]any) string { return "" }}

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
