// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package cloudflare

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "abcdefghijklmnopqrstuvwxyz0123456789ABCD"

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(testToken, WithEndpoint(server.URL, server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func reply(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	data, _ := json.Marshal(result)
	success := status < 300
	errorsJSON := "[]"
	if !success {
		errorsJSON = `[{"code":10000,"message":"Authentication error"}]`
	}
	io.WriteString(w, `{"success":`+map[bool]string{true: "true", false: "false"}[success]+`,"errors":`+errorsJSON+`,"messages":[],"result":`+string(data)+`}`)
}

func TestNewRejectsOtherText(t *testing.T) {
	for _, text := range []string{"", "short", "has spaces in it which are not allowed at all", strings.Repeat("a", 300), "eyJ" + strings.Repeat("x", 20) + "=="} {
		if _, err := New(text); err != ErrInvalidToken {
			t.Errorf("New(%q) = %v", text, err)
		}
	}
	if _, err := New("  " + testToken + "\n"); err != nil {
		t.Errorf("surrounding space: %v", err)
	}
}

func TestRequestsCarryTheTokenOnlyInTheHeader(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Error("the token is in the URL")
		}
		if r.URL.Path != "/zones" || r.URL.Query().Get("name") != "example.com" || r.URL.Query().Get("status") != "active" {
			t.Errorf("unexpected request %s", r.URL)
		}
		reply(w, 200, []Zone{{ID: "z1", Name: "example.com", Status: "active", Account: Account{ID: "a1"}}})
	})
	zone, err := client.FindZone(context.Background(), "Example.com")
	if err != nil || zone.ID != "z1" || zone.Account.ID != "a1" {
		t.Fatalf("FindZone = %+v, %v", zone, err)
	}
	if strings.Contains(client.String()+client.GoString(), testToken) {
		t.Error("the client prints its token")
	}
}

func TestErrorsNameThePermissionAndNeverTheToken(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"success":false,"errors":[{"code":10001,"message":"Unauthorized to access requested resource"}],"result":null}`)
	})
	_, err := client.Records(context.Background(), "z1", "api.example.com")
	if err == nil || !strings.Contains(err.Error(), PermissionDNS) {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Error("the error includes the token")
	}
	invalid := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}],"result":null}`)
	})
	if _, err := invalid.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "refused the API token") {
		t.Fatalf("invalid token error = %v", err)
	}
	malformed := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"success":false,"errors":[{"code":6003,"message":"Invalid request headers","error_chain":[{"code":6111,"message":"Invalid format for Authorization header"}]}],"result":null}`)
	})
	if _, err := malformed.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "refused the API token") {
		t.Fatalf("malformed token error = %v", err)
	}
	unauthorized := testClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusUnauthorized, nil) })
	if _, err := unauthorized.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "refused the API token") {
		t.Fatalf("401 error = %v", err)
	}
}

func TestRedirectsAreRefused(t *testing.T) {
	var leaked bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked = true
		}
		reply(w, 200, []Zone{})
	}))
	defer elsewhere.Close()
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/zones", http.StatusFound)
	})
	// The client used by WithEndpoint is the test server's; use the
	// production redirect policy.
	production, _ := New(testToken)
	client.http.CheckRedirect = production.http.CheckRedirect
	if _, err := client.Zones(context.Background()); err == nil {
		t.Error("a redirect was followed")
	}
	if leaked {
		t.Error("the token was sent to the redirect target")
	}
}

func TestConfigurationKeepsWhatItDoesntManage(t *testing.T) {
	var written map[string]any
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/a1/cfd_tunnel/t1/configurations" {
			t.Errorf("path %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"success":true,"errors":[],"result":{"config":{"ingress":[` +
				`{"hostname":"a.example.com","service":"http://web:80","originRequest":{"noTLSVerify":true,"custom":1}},` +
				`{"service":"http_status:404"}],"originRequest":{"connectTimeout":10},"warp-routing":{"enabled":false}}}}`))
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			json.Unmarshal(body, &written)
			reply(w, 200, map[string]any{})
		}
	})
	configuration, err := client.Configuration(context.Background(), "a1", "t1")
	if err != nil || len(configuration.Ingress) != 2 || string(configuration.Ingress[0].OriginRequest) != `{"noTLSVerify":true,"custom":1}` {
		t.Fatalf("Configuration = %+v, %v", configuration, err)
	}
	if err := client.SetConfiguration(context.Background(), "a1", "t1", configuration); err != nil {
		t.Fatal(err)
	}
	config := written["config"].(map[string]any)
	if config["originRequest"] == nil || config["warp-routing"] == nil {
		t.Errorf("other settings were dropped: %v", config)
	}
	first := config["ingress"].([]any)[0].(map[string]any)
	if first["originRequest"].(map[string]any)["custom"] != float64(1) {
		t.Errorf("a rule's origin settings changed: %v", first)
	}
}

func TestZonesPages(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		w.Write([]byte(`{"success":true,"errors":[],"result":[{"id":"z` + page + `","name":"d` + page + `.com","status":"active","account":{"id":"a"}}],` +
			`"result_info":{"page":` + page + `,"total_pages":2}}`))
	})
	zones, err := client.Zones(context.Background())
	if err != nil || len(zones) != 2 || zones[1].ID != "z2" {
		t.Fatalf("Zones = %+v, %v", zones, err)
	}
}

func TestTunnelTokenAndRecords(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/a1/cfd_tunnel/t1/token":
			reply(w, 200, "eyJhIjoiYSJ9")
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/dns_records":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["type"] != "CNAME" || body["content"] != "t1.cfargotunnel.com" || body["proxied"] != true || body["name"] != "api.example.com" {
				t.Errorf("record body %v", body)
			}
			reply(w, 200, Record{ID: "r1", Type: "CNAME", Name: "api.example.com", Content: "t1.cfargotunnel.com", Proxied: true})
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/dns_records/gone":
			reply(w, http.StatusNotFound, nil)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	})
	token, err := client.TunnelToken(context.Background(), "a1", "t1")
	if err != nil || token != "eyJhIjoiYSJ9" {
		t.Fatalf("TunnelToken = %q, %v", token, err)
	}
	record, err := client.CreateTunnelRecord(context.Background(), "z1", "API.example.com", "t1", "offload: x")
	if err != nil || record.ID != "r1" {
		t.Fatalf("CreateTunnelRecord = %+v, %v", record, err)
	}
	if err := client.DeleteRecord(context.Background(), "z1", "gone"); err != nil {
		t.Errorf("deleting a record that's gone: %v", err)
	}
}
