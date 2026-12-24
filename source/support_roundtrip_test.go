package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercise the Go client against the production Worker module with a disposable
// SQLite database. Keep TLS verification enabled, even in this local test.
func TestSupportWorkerRoundTrip(t *testing.T) {
	if os.Getenv("BRIDGE_TEST_SUPPORT_NODE") != "1" {
		t.Skip("requires Node 24 and the local support fixture")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../support/local.mjs", "--empty")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	stdout := bufio.NewScanner(pipe)
	if !stdout.Scan() {
		t.Fatal("test server did not start")
	}
	local, err := url.Parse(stdout.Text())
	if err != nil || local.Scheme != "http" || local.Hostname() != "127.0.0.1" || local.Port() == "" || !stdout.Scan() {
		t.Fatal("invalid local test server")
	}
	admin := stdout.Text()
	proxy := httputil.NewSingleHostReverseProxy(local)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = local.Host
		proxy.ServeHTTP(w, r)
	}))
	defer server.Close()
	desk := playerSupport(t.TempDir())
	desk.client, desk.origin = server.Client(), server.URL
	request := func(method, path, body string) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/v1/admin"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+admin)
		req.Header.Set("Content-Type", "application/json")
		res, err := desk.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("admin HTTP %d", res.StatusCode)
		}
		return string(b)
	}
	e, err := desk.create(supportPayload{Kind: "idea", Title: "Aviso de parada", Body: "Sinalizar o lado da porta acessível.", Locale: "pt"})
	if err != nil {
		t.Fatal(err)
	}
	if err = desk.sync(ctx, e); err != nil {
		t.Fatal(err)
	}
	if entry := desk.entries()[0]; entry.Reply.Status != "review" || entry.Reply.Revision != 1 {
		t.Fatal("no receipt")
	}
	inbox := request("GET", "?kind=idea", "")
	if !strings.Contains(inbox, e.Payload.Title) || strings.Contains(inbox, e.Secret) || strings.Contains(inbox, admin) {
		t.Fatal("wrong inbox fields")
	}
	for i, status := range []string{"planned", "doing", "shipped"} {
		release := ""
		if status == "shipped" {
			release = "2.2.3.7"
		}
		b, _ := json.Marshal(map[string]any{"revision": i + 1, "status": status, "response": "Olá! A equipe recebeu sua ideia.", "release": release})
		request("PATCH", "/"+e.Payload.ID, string(b))
		if err := desk.sync(ctx, desk.entries()[0]); err != nil {
			t.Fatal(err)
		}
		r := desk.entries()[0].Reply
		if r.Status != status || r.Release != release || r.Revision != int64(i+2) || !strings.Contains(r.Response, "Olá!") {
			t.Fatal("decision lost in transit")
		}
	}
	if err := desk.remove(ctx, desk.entries()[0]); err != nil {
		t.Fatal(err)
	}
	if len(desk.entries()) != 0 || strings.Contains(request("GET", "", ""), e.Payload.ID) {
		t.Fatal("deleted item remained visible")
	}
	if err := desk.consent(true); err != nil {
		t.Fatal(err)
	}
	desk.fault("ru", "backup", fmt.Errorf("PRIVATE-PATH: %w", os.ErrPermission))
	desk.flushFaults(ctx)
	report := request("GET", "?kind=fault", "")
	if !strings.Contains(report, "permission") || !strings.Contains(report, "backup") || strings.Contains(report, "PRIVATE-PATH") || desk.entries()[0].Reply.Status != "review" {
		t.Fatal("diagnostic failed")
	}
}
