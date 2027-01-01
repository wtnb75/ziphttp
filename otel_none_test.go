//go:build !otel

package main

import "testing"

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
