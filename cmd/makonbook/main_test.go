package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/satresults"
)

// TestMain: satresults.ReadPDF starts this program again as `makonbook
// read-report`, with no environment.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == satresults.ReadCommand {
		if err := run(context.Background(), os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestReadReport(t *testing.T) {
	if _, err := satresults.ReadPDF(t.Context(), []byte("not a PDF")); !errors.Is(err, satresults.ErrNotReport) {
		t.Errorf("the reader's answer: %v", err)
	}
}

func TestRunRejectsBadUsageBeforeLoadingConfig(t *testing.T) {
	noEnv := func(string) string { return "" }
	for _, args := range [][]string{
		nil, {"bogus"}, {"migrate"}, {"migrate", "sideways"}, {"serve", "extra"},
		{"sync"}, {"sync", "partial"}, {"sync", "full", "--yolo"}, {"worker", "now"},
		{"reset-password"}, {"reset-password", "admin", "1"}, {"reset-password", "student", "x"},
		{"reset-password", "student", "99999999999"},
		{"sms"}, {"sms", "test"}, {"sms", "send", "+998901234567"}, {"sms", "test", "+998901234567", "extra"},
		{"admin", "grant", "employee", "1", "--super"}, {"admin", "grant", "employee", "1", "--offices", "NOVZA"},
		{"admin", "grant", "employee", "1", "--role", "boss"}, {"admin", "grant", "employee", "1", "--role", "admin"},
		{"admin", "grant", "employee", "1", "--role", "it", "--offices", "NOVZA"}, {"admin", "grant", "student", "1", "--role", "it"},
		{"admin", "account", "create", "madina.k", "--role", "ceo"}, {"admin", "account", "create", "madina.k", "Madina K", "--role", "admin"},
		{"admin", "account", "create", "madina.k", " ", "--role", "ceo"}, {"admin", "account", "link"}, {"admin", "account", "delete", "madina.k"},
	} {
		if err := run(t.Context(), args, noEnv, io.Discard, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want errUsage", args, err)
		}
	}
}

func TestRunReportsConfigErrors(t *testing.T) {
	err := run(t.Context(), []string{"serve"}, func(string) string { return "" }, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("err = %v, want DATABASE_URL error", err)
	}
}

func TestSyncCommandsRequireHolliHopSettings(t *testing.T) {
	env := func(k string) string {
		if k == "DATABASE_URL" {
			return "postgres://localhost/x"
		}
		return ""
	}
	for _, args := range [][]string{{"worker"}, {"sync", "full", "--allow-mass-change"}} {
		err := run(t.Context(), args, env, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "HOLLIHOP_AUTHKEY") {
			t.Errorf("run(%q) = %v, want HolliHop config error", args, err)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	env := func(k string) string {
		if k == "HTTP_ADDR" {
			return addr
		}
		return ""
	}
	if err := run(t.Context(), []string{"healthcheck"}, env, io.Discard, io.Discard); err != nil {
		t.Errorf("healthy server: %v", err)
	}
	srv.Close()
	if err := run(t.Context(), []string{"healthcheck"}, env, io.Discard, io.Discard); err == nil {
		t.Error("stopped server reported healthy")
	}
}

func TestValidAdminArgs(t *testing.T) {
	for _, args := range [][]string{
		{"admin", "grant", "employee", "1", "--role", "ceo"}, {"admin", "grant", "teacher", "10", "--role", "it"},
		{"admin", "grant", "employee", "1", "--role", "manager"}, {"admin", "grant", "employee", "1", "--role", "methodist"},
		{"admin", "grant", "employee", "1", "--role", "examiner"}, {"admin", "grant", "employee", "1", "--role", "admin", "--offices", "NOVZA,3"},
		{"admin", "revoke", "teacher", "10"}, {"admin", "list"}, {"admin", "revoke", "account", "3"},
		{"admin", "account", "create", "madina.k", "Madina Karimova", "--role", "ceo"},
		{"admin", "account", "create", "madina.k", "Madina Karimova", "--role", "admin", "--offices", "NOVZA"},
		{"admin", "account", "link", "madina.k"}, {"admin", "grant", "account", "3", "--role", "examiner"},
	} {
		if !validAdminArgs(args) {
			t.Errorf("validAdminArgs(%q) = false", args)
		}
	}
}
