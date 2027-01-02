//go:build !otel

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInitOtelUnsupported(t *testing.T) {
	t.Parallel()
	cmd := &WebServer{}
	stop, handler, err := cmd.init_otel(&cmd.handler, "test")
	if err == nil {
		t.Error("expected error from unsupported opentelemetry build")
	}
	if stop != nil {
		t.Error("expected nil stop func")
	}
	if handler != nil {
		t.Error("expected nil handler", handler)
	}
}

func TestWebServerExecuteOpenTelemetryUnsupported(t *testing.T) {
	zipname := prepare_testzip(t)
	setWebServerArchive(t, zipname)
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	sigs := injectSignals(t)
	cmd := &WebServer{OpenTelemetry: true, WriteTimeout: 5 * time.Second}
	addr, done := startWebServer(t, cmd)

	resp, err := http.Get("http://" + addr + "/512b.txt")
	if err != nil {
		t.Fatalf("request served without opentelemetry: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	sigs <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute did not return after SIGTERM")
	}

	out := buf.String()
	if !strings.Contains(out, "level=ERROR") {
		t.Errorf("expected an ERROR log for unsupported opentelemetry, got %q", out)
	}
	if !strings.Contains(out, "observability disabled") {
		t.Errorf("expected the error log to say observability is disabled, got %q", out)
	}
}
