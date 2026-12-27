package main

import (
	"os"
	"strings"
	"testing"
)

// The DNS-rebinding guard lives in internal/server but only protects the box
// if the LAN listener actually uses it.
func TestLANListenerRejectsForeignHosts(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "&http.Server{Addr: cfg.Listen, Handler: server.RejectForeignHostsExcept(handler, publicCertificate.Allows, additionalHosts...),") {
		t.Fatal("the cfg.Listen HTTP server must wrap its handler with server.RejectForeignHostsExcept")
	}
}
