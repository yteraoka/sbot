package client

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testToken  = "test-token"
	testSecret = "test-secret"
)

// recordedRequest holds what the fake API server received.
type recordedRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// newTestClient starts a fake SwitchBot API server that answers every request
// with the given HTTP status and body, and returns a client pointed at it.
func newTestClient(t *testing.T, status int, body string) (*Client, *[]recordedRequest) {
	t.Helper()
	var reqs []recordedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
		}
		reqs = append(reqs, recordedRequest{
			Method: r.Method,
			Path:   r.URL.Path,
			Header: r.Header.Clone(),
			Body:   b,
		})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(testToken, testSecret)
	c.baseURL = srv.URL
	return c, &reqs
}

// newRoutingTestClient starts a fake server that answers by request path.
func newRoutingTestClient(t *testing.T, routes map[string]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(testToken, testSecret)
	c.baseURL = srv.URL
	return c
}

func onlyRequest(t *testing.T, reqs *[]recordedRequest) recordedRequest {
	t.Helper()
	if len(*reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(*reqs))
	}
	return (*reqs)[0]
}

func assertErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got %q", want, err.Error())
	}
}

func TestNewClient(t *testing.T) {
	c := NewClient(testToken, testSecret)
	if c.baseURL != defaultAPIBaseURL {
		t.Errorf("baseURL = %q, want %q", c.baseURL, defaultAPIBaseURL)
	}
	if c.token != testToken || c.secret != testSecret {
		t.Errorf("unexpected token/secret: %q/%q", c.token, c.secret)
	}
	if c.httpClient == nil || c.httpClient.Timeout == 0 {
		t.Errorf("httpClient must be set with a timeout")
	}
}

func TestNewAuthHeaders(t *testing.T) {
	c := NewClient(testToken, testSecret)
	h := c.newAuthHeaders()

	if h.Token != testToken {
		t.Errorf("Token = %q, want %q", h.Token, testToken)
	}
	if h.T == "" || h.Nonce == "" {
		t.Fatalf("T and Nonce must not be empty: %+v", h)
	}

	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(testToken + h.T + h.Nonce))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if h.Sign != want {
		t.Errorf("Sign = %q, want %q", h.Sign, want)
	}

	if h2 := c.newAuthHeaders(); h2.Nonce == h.Nonce {
		t.Errorf("nonce must be unique per request")
	}
}

func TestRequestHeaders(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)
	if _, err := c.ListDevices(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)

	if got := r.Header.Get("Authorization"); got != testToken {
		t.Errorf("Authorization = %q, want %q", got, testToken)
	}
	for _, k := range []string{"sign", "nonce", "t"} {
		if r.Header.Get(k) == "" {
			t.Errorf("header %q must be set", k)
		}
	}
	if got := r.Header.Get("Content-Type"); got != "application/json; charset=utf8" {
		t.Errorf("Content-Type = %q", got)
	}

	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(testToken + r.Header.Get("t") + r.Header.Get("nonce")))
	if want := base64.StdEncoding.EncodeToString(mac.Sum(nil)); r.Header.Get("sign") != want {
		t.Errorf("sign header = %q, want %q", r.Header.Get("sign"), want)
	}
}

func TestListDevices(t *testing.T) {
	body := `{"statusCode":100,"message":"success","body":{
		"deviceList":[{"deviceId":"D1","deviceName":"Bulb","deviceType":"Color Bulb","enableCloudService":true,"hubDeviceId":"H1"}],
		"infraredRemoteList":[{"deviceId":"R1","deviceName":"TV","remoteType":"TV","hubDeviceId":"H1"}]}}`
	c, reqs := newTestClient(t, http.StatusOK, body)

	resp, err := c.ListDevices()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodGet || r.Path != "/v1.1/devices" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}

	wantDevice := Device{ID: "D1", Name: "Bulb", Type: "Color Bulb", CloudService: true, HubDeviceID: "H1"}
	if len(resp.DeviceList) != 1 || resp.DeviceList[0] != wantDevice {
		t.Errorf("DeviceList = %+v", resp.DeviceList)
	}
	wantRemote := InfraredRemote{ID: "R1", Name: "TV", RemoteType: "TV", HubDeviceID: "H1"}
	if len(resp.InfraredRemoteList) != 1 || resp.InfraredRemoteList[0] != wantRemote {
		t.Errorf("InfraredRemoteList = %+v", resp.InfraredRemoteList)
	}
}

func TestListDevicesErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"api error", `{"statusCode":190,"message":"unknown command"}`, "API error: unknown command (status code: 190)"},
		{"invalid json", `not json`, "failed to parse API response"},
		{"invalid body", `{"statusCode":100,"body":"oops"}`, "failed to parse device list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, http.StatusOK, tt.body)
			_, err := c.ListDevices()
			assertErrorContains(t, err, tt.want)
		})
	}
}

func TestListDevicesConnectionError(t *testing.T) {
	c := NewClient(testToken, testSecret)
	c.baseURL = "http://127.0.0.1:0"
	if _, err := c.ListDevices(); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestListScenes(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK,
		`{"statusCode":100,"message":"success","body":[{"sceneId":"S1","sceneName":"Good night"},{"sceneId":"S2","sceneName":"Morning"}]}`)

	scenes, err := c.ListScenes()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodGet || r.Path != "/v1.1/scenes" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	want := []Scene{{ID: "S1", Name: "Good night"}, {ID: "S2", Name: "Morning"}}
	if len(scenes) != len(want) || scenes[0] != want[0] || scenes[1] != want[1] {
		t.Errorf("scenes = %+v, want %+v", scenes, want)
	}
}

func TestListScenesErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"api error", `{"statusCode":500,"message":"boom"}`, "API error: boom (status code: 500)"},
		{"invalid json", `<html>`, "failed to parse API response"},
		{"invalid body", `{"statusCode":100,"body":{}}`, "failed to parse scene list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, http.StatusOK, tt.body)
			_, err := c.ListScenes()
			assertErrorContains(t, err, tt.want)
		})
	}
}

func TestGetDeviceStatus(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK,
		`{"statusCode":100,"message":"success","body":{"deviceId":"D1","power":"on"}}`)

	status, err := c.GetDeviceStatus("D1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodGet || r.Path != "/v1.1/devices/D1/status" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}

	var got map[string]string
	if err := json.Unmarshal(status, &got); err != nil {
		t.Fatalf("status is not valid JSON: %v", err)
	}
	if got["deviceId"] != "D1" || got["power"] != "on" {
		t.Errorf("status = %v", got)
	}
}

func TestGetDeviceStatusErrors(t *testing.T) {
	c, _ := newTestClient(t, http.StatusOK, `{"statusCode":161,"message":"device offline"}`)
	_, err := c.GetDeviceStatus("D1")
	assertErrorContains(t, err, "API error: device offline (status code: 161)")

	c, _ = newTestClient(t, http.StatusOK, `garbage`)
	_, err = c.GetDeviceStatus("D1")
	assertErrorContains(t, err, "failed to parse API response")
}

func TestSendCommand(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

	if err := c.SendCommand("D1", "setBrightness", "50"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/devices/D1/commands" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	var got CommandRequestBody
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatalf("invalid request body: %v", err)
	}
	want := CommandRequestBody{Command: "setBrightness", Parameter: "50", CommandType: "command"}
	if got != want {
		t.Errorf("body = %+v, want %+v", got, want)
	}
}

func TestSendCustomizeCommand(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

	if err := c.SendCustomizeCommand("R1", "Netflix"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/devices/R1/commands" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	var got CommandRequestBody
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatalf("invalid request body: %v", err)
	}
	want := CommandRequestBody{Command: "Netflix", Parameter: "default", CommandType: "customize"}
	if got != want {
		t.Errorf("body = %+v, want %+v", got, want)
	}
}

func TestExecuteScene(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

	if err := c.ExecuteScene("S1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/scenes/S1/execute" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
}

// TestCommandResponseHandling covers the response handling shared by the
// endpoints that do not return a body: a non-JSON 2xx response is treated as
// success, while a non-JSON error response and an API error are failures.
func TestCommandResponseHandling(t *testing.T) {
	calls := map[string]func(*Client) error{
		"SendCommand":          func(c *Client) error { return c.SendCommand("D1", "turnOn", "default") },
		"SendCustomizeCommand": func(c *Client) error { return c.SendCustomizeCommand("D1", "button") },
		"ExecuteScene":         func(c *Client) error { return c.ExecuteScene("S1") },
		"SetupWebhook":         func(c *Client) error { return c.SetupWebhook("https://example.com/hook") },
		"DeleteWebhook":        func(c *Client) error { return c.DeleteWebhook("https://example.com/hook") },
		"UpdateWebhook":        func(c *Client) error { return c.UpdateWebhook("https://example.com/hook", true) },
	}
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"success", http.StatusOK, `{"statusCode":100,"message":"success"}`, ""},
		{"non-json 2xx", http.StatusNoContent, ``, ""},
		{"non-json error", http.StatusInternalServerError, `Internal Server Error`, "failed to parse API response"},
		{"api error", http.StatusOK, `{"statusCode":160,"message":"command not supported"}`, "API error: command not supported (status code: 160)"},
	}

	for name, call := range calls {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				c, _ := newTestClient(t, tc.status, tc.body)
				err := call(c)
				if tc.wantErr == "" {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					return
				}
				assertErrorContains(t, err, tc.wantErr)
			})
		}
	}
}

func TestSetupWebhook(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

	if err := c.SetupWebhook("https://example.com/hook"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/webhook/setupWebhook" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	var got WebhookSetupPayload
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatalf("invalid request body: %v", err)
	}
	want := WebhookSetupPayload{Action: "setupWebhook", URL: "https://example.com/hook", DeviceList: "ALL"}
	if got != want {
		t.Errorf("body = %+v, want %+v", got, want)
	}
}

func TestDeleteWebhook(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

	if err := c.DeleteWebhook("https://example.com/hook"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/webhook/deleteWebhook" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	var got WebhookDeletePayload
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatalf("invalid request body: %v", err)
	}
	want := WebhookDeletePayload{Action: "deleteWebhook", URL: "https://example.com/hook"}
	if got != want {
		t.Errorf("body = %+v, want %+v", got, want)
	}
}

func TestUpdateWebhook(t *testing.T) {
	for _, enable := range []bool{true, false} {
		c, reqs := newTestClient(t, http.StatusOK, `{"statusCode":100,"message":"success","body":{}}`)

		if err := c.UpdateWebhook("https://example.com/hook", enable); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		r := onlyRequest(t, reqs)
		if r.Method != http.MethodPost || r.Path != "/v1.1/webhook/updateWebhook" {
			t.Errorf("request = %s %s", r.Method, r.Path)
		}
		var got WebhookUpdatePayload
		if err := json.Unmarshal(r.Body, &got); err != nil {
			t.Fatalf("invalid request body: %v", err)
		}
		want := WebhookUpdatePayload{
			Action: "updateWebhook",
			Config: WebhookUpdateConfig{URL: "https://example.com/hook", Enable: enable},
		}
		if got != want {
			t.Errorf("body = %+v, want %+v", got, want)
		}
	}
}

func TestGetWebhook(t *testing.T) {
	c, reqs := newTestClient(t, http.StatusOK,
		`{"statusCode":100,"message":"success","body":{"urls":["https://example.com/hook","https://example.com/other"]}}`)

	url, err := c.GetWebhook()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "https://example.com/hook" {
		t.Errorf("url = %q", url)
	}
	r := onlyRequest(t, reqs)
	if r.Method != http.MethodPost || r.Path != "/v1.1/webhook/queryWebhook" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	var got WebhookGetPayload
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatalf("invalid request body: %v", err)
	}
	if got.Action != "queryUrl" {
		t.Errorf("action = %q, want queryUrl", got.Action)
	}
}

func TestGetWebhookErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"no url", `{"statusCode":100,"body":{"urls":[]}}`, "no webhook URL found"},
		{"api error", `{"statusCode":190,"message":"bad"}`, "API error: bad (status code: 190)"},
		{"invalid json", `nope`, "failed to parse API response"},
		{"invalid body", `{"statusCode":100,"body":[]}`, "failed to parse webhook response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, http.StatusOK, tt.body)
			_, err := c.GetWebhook()
			assertErrorContains(t, err, tt.want)
		})
	}
}

const devicesFixture = `{"statusCode":100,"message":"success","body":{
	"deviceList":[
		{"deviceId":"D1","deviceName":"Living Bulb"},
		{"deviceId":"D2","deviceName":"Dup"},
		{"deviceId":"D3","deviceName":"Dup"},
		{"deviceId":"D4","deviceName":"R1"}
	],
	"infraredRemoteList":[
		{"deviceId":"R1","deviceName":"Living TV"},
		{"deviceId":"R2","deviceName":"Bedroom AC"}
	]}}`

func TestGetDeviceID(t *testing.T) {
	c := newRoutingTestClient(t, map[string]string{"/v1.1/devices": devicesFixture})

	tests := []struct {
		input   string
		want    string
		wantErr string
	}{
		{input: "D1", want: "D1"},
		{input: "Living Bulb", want: "D1"},
		{input: "R2", want: "R2"},
		{input: "Bedroom AC", want: "R2"},
		// An ID match takes precedence over a device named the same.
		{input: "R1", want: "R1"},
		{input: "Dup", wantErr: "multiple devices found with name 'Dup'"},
		{input: "missing", wantErr: "no device found with name or ID 'missing'"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := c.GetDeviceID(tt.input)
			if tt.wantErr != "" {
				assertErrorContains(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("GetDeviceID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestGetDeviceIDListError(t *testing.T) {
	c := newRoutingTestClient(t, map[string]string{"/v1.1/devices": `{"statusCode":401,"message":"Unauthorized"}`})
	_, err := c.GetDeviceID("D1")
	assertErrorContains(t, err, "could not list devices to find ID")
}

func TestGetSceneID(t *testing.T) {
	c := newRoutingTestClient(t, map[string]string{"/v1.1/scenes": `{"statusCode":100,"body":[
		{"sceneId":"S1","sceneName":"Good night"},
		{"sceneId":"S2","sceneName":"Dup"},
		{"sceneId":"S3","sceneName":"Dup"},
		{"sceneId":"S4","sceneName":"S1"}
	]}`})

	tests := []struct {
		input   string
		want    string
		wantErr string
	}{
		{input: "S1", want: "S1"},
		{input: "Good night", want: "S1"},
		{input: "S3", want: "S3"},
		{input: "Dup", wantErr: "multiple scenes found with name 'Dup'"},
		{input: "missing", wantErr: "no scene found with name or ID 'missing'"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := c.GetSceneID(tt.input)
			if tt.wantErr != "" {
				assertErrorContains(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("GetSceneID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestGetSceneIDListError(t *testing.T) {
	c := newRoutingTestClient(t, map[string]string{"/v1.1/scenes": `{"statusCode":401,"message":"Unauthorized"}`})
	_, err := c.GetSceneID("S1")
	assertErrorContains(t, err, "could not list scenes to find ID")
}
