package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSupportPrivacyConsentAndRetry(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var attempts atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var p supportPayload
		if json.Unmarshal(b, &p) != nil || !p.valid() || p.Kind != "fault" || p.Code != "permission" ||
			strings.Contains(string(b), "PRIVATE") || strings.Contains(string(b), "Secret") || strings.Contains(string(b), r.Header.Get("Authorization")) {
			t.Error("unexpected data on wire")
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, "{\"id\":%q,\"status\":\"review\",\"revision\":1}", p.ID)
	}))
	defer s.Close()
	dir := t.TempDir()
	d := playerSupport(dir)
	d.origin, d.client = s.URL, s.Client()
	failure := fmt.Errorf("PRIVATE user path: %w", os.ErrPermission)
	d.fault("pt", "activation", failure)
	if len(d.entries()) != 0 {
		t.Fatal("recorded before consent")
	}
	if err := d.consent(true); err != nil {
		t.Fatal(err)
	}
	d.fault("pt", "activation", context.Canceled)
	d.fault("pt", "activation", failure)
	d.fault("pt", "activation", failure)
	if len(d.entries()) != 1 || attempts.Load() != 0 {
		t.Fatal("duplicate or premature transmission")
	}
	d.flushFaults(context.Background())
	if d.entries()[0].Reply.Status != "" {
		t.Fatal("failed request marked as delivered")
	}
	d.flushFaults(context.Background())
	d.flushFaults(context.Background())
	if d.entries()[0].Reply.Status != "review" || attempts.Load() != 2 {
		t.Fatal("receipt not saved")
	}
	d.fault("pt", "backup", errors.New("PRIVATE"))
	if err := d.consent(false); err != nil {
		t.Fatal(err)
	}
	d.flushFaults(context.Background())
	if len(d.entries()) != 1 || attempts.Load() != 2 || d.enabled() {
		t.Fatal("opt-out failed")
	}
	if err := d.consent(true); err != nil {
		t.Fatal(err)
	}
	d.origin = "https://changed.invalid"
	if d.enabled() {
		t.Fatal("consent reused on different destination")
	}
	d.origin = "http://invalid"
	if d.configured() {
		t.Fatal("plaintext support endpoint")
	}
}

func TestSuggestionRequiresReceiptAndOwner(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := playerSupport(t.TempDir())
	e, err := d.create(supportPayload{Kind: "idea", Title: "Aviso na parada", Body: "Mostrar o lado correto da plataforma.", Locale: "pt"})
	if err != nil {
		t.Fatal(err)
	}
	if d.configured() || d.enabled() {
		t.Fatal("unexpected default service")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+e.Secret {
			t.Error("wrong ticket secret")
		}
		if r.Method == "POST" {
			fmt.Fprintf(w, "{\"id\":%q,\"status\":\"review\",\"revision\":1}", e.Payload.ID)
		} else {
			if r.URL.Path != "/v1/items/"+e.Payload.ID {
				t.Error("wrong item")
			}
			fmt.Fprintf(w, "{\"id\":%q,\"status\":\"shipped\",\"revision\":3,\"release\":\"2.2.3.8\",\"response\":\"Pronto!\"}", e.Payload.ID)
		}
	}))
	defer s.Close()
	d.origin, d.client = s.URL, s.Client()
	for _, want := range []string{"review", "shipped"} {
		if err = d.sync(context.Background(), d.entries()[0]); err != nil {
			t.Fatal(err)
		}
		if got := d.entries()[0].Reply.Status; got != want {
			t.Fatal(got, want)
		}
	}
	if d.entries()[0].Reply.Release != "2.2.3.8" || d.entries()[0].Reply.Response != "Pronto!" {
		t.Fatal("lost reviewer response")
	}
}

func TestSupportCrashCategories(t *testing.T) {
	for status, want := range map[uint32]string{0xc0000005: "access_violation", 0xc0000135: "missing_runtime",
		0xc000007b: "bad_image", 0xc0000017: "no_memory", 0xd1234567: "exit"} {
		if code := supportExitCode(status); code != want {
			t.Fatalf("status %d: %s", status, code)
		}
	}
}

func TestSupportLimitsAndNoReplayToNewService(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := playerSupport(t.TempDir())
	d.origin = "https://old.invalid"
	if err := d.consent(true); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"config", "activation", "trip", "backup", "launch", "multiplayer", "game"} {
		d.fault("pt", stage, errors.New("local only"))
	}
	if len(d.entries()) != 5 {
		t.Fatal("daily diagnostic limit")
	}
	old := d.entries()[0]
	d.origin = "https://new.invalid"
	if d.enabled() {
		t.Fatal("consent leaked")
	}
	if err := d.sync(context.Background(), old); !errors.Is(err, os.ErrInvalid) {
		t.Fatal("unexpected origin")
	}
}

func TestSupportClearKeepsDraftsOpenAndUnconfirmed(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := playerSupport(t.TempDir())
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("invalid removal request")
		}
		if calls.Add(1) == 2 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	d.origin, d.client = server.URL, server.Client()
	var rows []supportEntry
	for _, status := range []string{"", "review", "planned", "doing", "shipped", "declined"} {
		e, err := d.create(supportPayload{Kind: "idea", Title: "Aviso", Body: "Sinalizar a parada.", Locale: "pt"})
		if err != nil {
			t.Fatal(err)
		}
		e.Reply.Status = status
		if err = d.save(e); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, e)
	}
	if err := d.clearCompleted(context.Background(), rows); err == nil || len(d.entries()) != 5 {
		t.Fatal("a failed deletion lost a receipt")
	}
	if err := d.clearCompleted(context.Background(), d.entries()); err != nil {
		t.Fatal(err)
	}
	left := d.entries()
	if len(left) != 4 || len(completedRequests(left)) != 0 || calls.Load() != 3 {
		t.Fatal("cleanup removed an open request or kept a closed one")
	}
}
