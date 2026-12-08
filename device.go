package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	deviceBase         = "https://github.com"
	deviceClientID     = "Iv23liFEq6dF9ABLEueS"
	deviceCodePath     = "/login/device/code"
	deviceGrantPath    = "/login/oauth/access_token"
	deviceGrantType    = "urn:ietf:params:oauth:grant-type:device_code"
	deviceCodeKey      = "cli.connector.device_code"
	deviceCodeParam    = "Code"
	deviceLinkParam    = "Link"
	defaultDevicePoll  = 5 * time.Second
	deviceSlowDownStep = 5 * time.Second
	maxDeviceReply     = 64 << 10
	deviceFormClientID = "client_id"
	deviceFormCode     = "device_code"
	deviceFormGrant    = "grant_type"
)

const (
	deviceErrPending  = "authorization_pending"
	deviceErrSlowDown = "slow_down"
	deviceErrExpired  = "expired_token"
	deviceErrDenied   = "access_denied"
	deviceErrNoApp    = "incorrect_client_credentials"
	deviceErrDisabled = "device_flow_disabled"
)

var (
	errDeviceExpired     = errors.New("the sign-in code expired")
	errDeviceDenied      = errors.New("the sign-in was denied on the forge")
	errDeviceRejected    = errors.New("the forge refused the sign-in")
	errDeviceUnavailable = errors.New("the herrscher app is not available for sign-in on the forge")
	errDeviceNoTerminal  = errors.New("the sign-in has no terminal to show its code")
)

type deviceFlow struct {
	client   *http.Client
	base     string
	clientID string
	wait     func(context.Context, time.Duration) error
	now      func() time.Time
}

type deviceCode struct {
	device          string
	user            string
	verificationURI string
	interval        time.Duration
	expiresAt       time.Time
}

type deviceCodeReply struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
	Error           string `json:"error"`
}

type deviceTokenReply struct {
	AccessToken string `json:"access_token"`
	Interval    int64  `json:"interval"`
	Error       string `json:"error"`
}

func newDeviceFlow(client *http.Client, base string) deviceFlow {
	return deviceFlow{client: client, base: base, clientID: deviceClientID, wait: waitForDevice, now: time.Now}
}

func signInDevice(ctx context.Context, run contracts.SignInRun) (map[string]contracts.ConnectorSecret, error) {
	return newDeviceFlow(newPluginClient(), deviceBase).signIn(ctx, run)
}

func (f deviceFlow) signIn(ctx context.Context, run contracts.SignInRun) (map[string]contracts.ConnectorSecret, error) {
	code, err := f.begin(ctx)
	if err != nil {
		return nil, err
	}
	if announceErr := announceDeviceCode(run, code); announceErr != nil {
		return nil, announceErr
	}
	token, err := f.await(ctx, code)
	if err != nil {
		return nil, err
	}
	secret, err := contracts.NewConnectorSecret(token)
	if err != nil {
		return nil, err
	}
	return map[string]contracts.ConnectorSecret{settingToken: secret}, nil
}

func announceDeviceCode(run contracts.SignInRun, code deviceCode) error {
	message := run.Text(deviceCodeKey, map[string]any{deviceLinkParam: code.verificationURI, deviceCodeParam: code.user})
	if run.Linked() {
		run.Link(code.verificationURI, message)
		return nil
	}
	if run.Terminal.Out == nil {
		return errDeviceNoTerminal
	}
	_, err := fmt.Fprintln(run.Terminal.Out, message)
	return err
}

func (f deviceFlow) begin(ctx context.Context) (deviceCode, error) {
	var reply deviceCodeReply
	status, err := f.post(ctx, f.base+deviceCodePath, url.Values{deviceFormClientID: {f.clientID}}, &reply)
	if err != nil {
		return deviceCode{}, err
	}
	if status == http.StatusNotFound || reply.Error == deviceErrNoApp || reply.Error == deviceErrDisabled {
		return deviceCode{}, errDeviceUnavailable
	}
	if status != http.StatusOK || reply.DeviceCode == "" || reply.UserCode == "" {
		return deviceCode{}, fmt.Errorf("sign-in code request: HTTP %d: %w", status, errDeviceRejected)
	}
	return deviceCode{
		device:          reply.DeviceCode,
		user:            reply.UserCode,
		verificationURI: reply.VerificationURI,
		interval:        secondsOrDefault(reply.Interval, defaultDevicePoll),
		expiresAt:       f.now().Add(time.Duration(reply.ExpiresIn) * time.Second),
	}, nil
}

func (f deviceFlow) await(ctx context.Context, code deviceCode) (string, error) {
	form := url.Values{
		deviceFormClientID: {f.clientID},
		deviceFormCode:     {code.device},
		deviceFormGrant:    {deviceGrantType},
	}
	interval := code.interval
	for f.now().Before(code.expiresAt) {
		if err := f.wait(ctx, interval); err != nil {
			return "", err
		}
		var reply deviceTokenReply
		status, err := f.post(ctx, f.base+deviceGrantPath, form, &reply)
		if err != nil {
			return "", err
		}
		if status != http.StatusOK && reply.Error == "" {
			return "", fmt.Errorf("sign-in: HTTP %d: %w", status, errDeviceRejected)
		}
		switch reply.Error {
		case "":
			if reply.AccessToken == "" {
				return "", fmt.Errorf("sign-in granted no token: %w", errDeviceRejected)
			}
			return reply.AccessToken, nil
		case deviceErrPending:
		case deviceErrSlowDown:
			interval = secondsOrDefault(reply.Interval, interval+deviceSlowDownStep)
		case deviceErrExpired:
			return "", errDeviceExpired
		case deviceErrDenied:
			return "", errDeviceDenied
		default:
			return "", fmt.Errorf("sign-in: %s: %w", reply.Error, errDeviceRejected)
		}
	}
	return "", errDeviceExpired
}

func (f deviceFlow) post(ctx context.Context, endpoint string, form url.Values, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, fmt.Errorf("build sign-in request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("reach the forge: %w", err)
	}
	status, readErr := readDeviceReply(resp, out)
	if closeErr := resp.Body.Close(); closeErr != nil {
		readErr = errors.Join(readErr, fmt.Errorf("close the forge answer: %w", closeErr))
	}
	return status, readErr
}

func readDeviceReply(resp *http.Response, out any) (int, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDeviceReply))
	if err != nil {
		return 0, fmt.Errorf("read the forge answer: %w", err)
	}
	if decodeErr := json.Unmarshal(raw, out); decodeErr != nil && resp.StatusCode == http.StatusOK {
		return resp.StatusCode, fmt.Errorf("decode the forge answer: %w", errDeviceRejected)
	}
	return resp.StatusCode, nil
}

func secondsOrDefault(seconds int64, fallback time.Duration) time.Duration {
	if seconds <= 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

func waitForDevice(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
