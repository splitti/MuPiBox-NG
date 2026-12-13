package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestQtGuestIPCEnforcesGrantsAndDoesNotProxySecrets(t *testing.T) {
	a, manager := sdkTestFixture(t, []string{"device-status", "playback"})
	request := func(method, payload string) string {
		return `{"method":"` + method + `","payload":` + payload + "}\n"
	}
	input := request("device.info", "{}") +
		request("device.system", "{}") +
		request("playback.status", "{}") +
		request("storage.get", `{"key":"private"}`) +
		request("camera.start", "{}") +
		request("admin.settings", "{}") +
		request("spotify.credentials", "{}") +
		request("host.capabilities", "{}") +
		request("app.exit", "{}")
	var output bytes.Buffer
	if err := a.serveQtGuestIPC(context.Background(), strings.NewReader(input), &output, manager, "community.tictactoe"); err != nil {
		t.Fatal(err)
	}
	var results []struct {
		Status int            `json:"status"`
		Body   map[string]any `json:"body"`
	}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var response struct {
			Status int            `json:"status"`
			Body   map[string]any `json:"body"`
		}
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			t.Fatal(err)
		}
		results = append(results, response)
	}
	if len(results) != 9 {
		t.Fatalf("unexpected responses: %d", len(results))
	}
	for i, want := range []int{200, 200, 200, 403, 403, 403, 403, 200, 200} {
		if results[i].Status != want {
			t.Errorf("request %d status: got %d want %d", i, results[i].Status, want)
		}
	}
	// SDK results may contain source metadata but no credential material.
	lower := strings.ToLower(output.String())
	for _, secret := range []string{"access_token", "refresh_token", "client_secret", "password", "spotify.credentials", "cookie"} {
		if strings.Contains(lower, secret) {
			t.Errorf("Qt guest response includes forbidden secret key %q", secret)
		}
	}
	if _, ok := results[0].Body["appId"]; ok {
		t.Fatal("device.info leaked app context")
	}
}

func TestQtGuestIPCRejectsOversizeAndInvalidIdentity(t *testing.T) {
	a, m := sdkTestFixture(t, nil)
	var output bytes.Buffer
	if err := a.serveQtGuestIPC(context.Background(), strings.NewReader("{}\n"), &output, m, "../../etc"); err == nil {
		t.Fatal("invalid app id accepted")
	}
	output.Reset()
	err := a.serveQtGuestIPC(context.Background(), strings.NewReader(strings.Repeat("X", maxQtGuestMessageBytes+100)+"\n"), &output, m, "community.tictactoe")
	if err == nil {
		t.Fatal("oversize request not rejected")
	}
}

func TestQtGuestIPCStopsWhenAppDisabled(t *testing.T) {
	a, m := sdkTestFixture(t, []string{"storage"})
	if err := m.SetEnabled("community.tictactoe", false); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err := a.serveQtGuestIPC(context.Background(), strings.NewReader(`{"method":"storage.get","payload":{"key":"score"}}`+"\n"), &output, m, "community.tictactoe")
	if err == nil || !strings.Contains(output.String(), `"status":403`) {
		t.Fatalf("disabled app not denied: %v %s", err, output.String())
	}
}

func TestQtGuestIPCStopsFloodingBeforeHostAPIFlood(t *testing.T) {
	a, manager := sdkTestFixture(t, nil)
	var input strings.Builder
	for i := 0; i < maxQtGuestRequestsPerSecond+1; i++ {
		input.WriteString("{\"method\":\"host.context\",\"payload\":{}}\n")
	}
	var output bytes.Buffer
	err := a.serveQtGuestIPC(context.Background(), strings.NewReader(input.String()), &output, manager, "community.tictactoe")
	if err == nil || !strings.Contains(output.String(), `"status":429`) {
		t.Fatalf("unbounded guest bridge flood: %v", err)
	}
}

func TestQtGuestIPCControllerIsExplicitAndAnonymized(t *testing.T) {
	testRequest := "{\"method\":\"guest.controller.snapshot\",\"payload\":{}}\n"
	a, noPerm := sdkTestFixture(t, nil)
	var denied bytes.Buffer
	if err := a.serveQtGuestIPC(context.Background(), strings.NewReader(testRequest), &denied, noPerm, "community.tictactoe"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(denied.String(), `"status":403`) {
		t.Fatalf("controller without permission: %s", denied.String())
	}

	a, permitted := sdkTestFixture(t, []string{"controller"})
	var accepted bytes.Buffer
	err := a.serveQtGuestIPC(context.Background(), strings.NewReader(testRequest+testRequest), &accepted, permitted, "community.tictactoe")
	if err != nil {
		t.Fatal(err)
	}
	var result []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(accepted.String()), "\n") {
		var item map[string]any
		if e := json.Unmarshal([]byte(line), &item); e != nil {
			t.Fatal(e)
		}
		result = append(result, item)
	}
	if len(result) != 2 || int(result[0]["status"].(float64)) != 200 ||
		int(result[1]["status"].(float64)) != 429 {
		t.Fatalf("controller protocol failed: %s", accepted.String())
	}
	body := result[0]["body"].(map[string]any)
	if _, found := body["name"]; found {
		t.Fatalf("controller name leaked: %s", accepted.String())
	}
	if _, found := body["connected"]; !found {
		t.Fatal("missing connected flag")
	}
}

func TestQtGuestOutputFailsClosedForCredentialKeys(t *testing.T) {
	for _, payload := range []string{
		`{"status":{"oauth":{"access_token":"leak"}}}`,
		`{"Api-Key":"leak"}`,
		`{"nested":[{"refreshToken":"leak"}]}`,
		`{"secretKey":"leak"}`,
		`{"token":"leak"}`,
		`{"passwordHash":"leak"}`,
		`not valid json`,
	} {
		if qtGuestResponseSafe([]byte(payload)) {
			t.Errorf("unsafe payload accepted: %s", payload)
		}
	}
	if !qtGuestResponseSafe([]byte(`{"state":"playing","title":"hello","position_ms":500}`)) {
		t.Fatal("legitimate playback metadata was blocked")
	}
}

func TestQtGuestIPCContextCancellationClosesInput(t *testing.T) {
	a, manager := sdkTestFixture(t, nil)
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var output bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- a.serveQtGuestIPC(ctx, reader, &output, manager, "community.tictactoe") }()
	cancel()
	select {
	case <-done: // An I/O error from closing the descriptor is expected.
	case <-time.After(2 * time.Second):
		t.Fatal("broker did not stop after cancellation")
	}
}

func TestQtGuestIPCBlocksSensitiveResponsePayload(t *testing.T) {
	a, manager := sdkTestFixture(t, []string{"storage"})
	// Even a future SDK handler that accidentally returns credential-looking
	// objects must fail closed at the outer guest boundary.
	if err := manager.StorageSet("community.tictactoe", "sensitive", json.RawMessage(`{"OAuth":{"access_token":"should-never-leak"}}`)); err != nil {
		t.Fatal(err)
	}
	input := `{"method":"storage.get","payload":{"key":"sensitive"}}` + "\n"
	var output bytes.Buffer
	if err := a.serveQtGuestIPC(context.Background(), strings.NewReader(input), &output, manager, "community.tictactoe"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"status":502`) ||
		strings.Contains(output.String(), "should-never-leak") {
		t.Fatalf("sensitive value leaked: %s", output.String())
	}
}

func TestQtGuestIPCRevokesOnPermissionChange(t *testing.T) {
	a, manager := sdkTestFixture(t, []string{"storage"})
	inReader, inWriter := io.Pipe()
	outReader, outWriter := io.Pipe()
	defer inWriter.Close()
	defer outReader.Close()
	done := make(chan error, 1)
	go func() {
		done <- a.serveQtGuestIPC(context.Background(), inReader, outWriter, manager, "community.tictactoe")
		_ = outWriter.Close()
	}()
	scan := bufio.NewScanner(outReader)
	write := func() {
		t.Helper()
		if _, err := io.WriteString(inWriter, `{"method":"host.context","payload":{}}`+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if !scan.Scan() || !strings.Contains(scan.Text(), `"status":200`) {
		t.Fatalf("initial request failed: %v %s", scan.Err(), scan.Text())
	}
	packageBytes := examplePluginPayload(t, `["storage","controller"]`)
	if _, err := manager.Install(packageBytes, []string{"storage", "controller"}); err != nil {
		t.Fatal(err)
	}
	write()
	if !scan.Scan() || !strings.Contains(scan.Text(), `"status":403`) {
		t.Fatalf("changed grants did not revoke session: %v %s", scan.Err(), scan.Text())
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("permission change failed to terminate guest")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("guest broker kept running after permission change")
	}
}

func TestQtGuestIPCRevokesOnReinstallEvenAtSameVersion(t *testing.T) {
	a, manager := sdkTestFixture(t, []string{"storage", "controller"})
	reader, writer := io.Pipe()
	responses, responseWriter := io.Pipe()
	defer writer.Close()
	defer responses.Close()
	finished := make(chan error, 1)
	go func() {
		finished <- a.serveQtGuestIPC(context.Background(), reader, responseWriter, manager, "community.tictactoe")
		_ = responseWriter.Close()
	}()
	replies := bufio.NewScanner(responses)
	request := func() {
		t.Helper()
		if _, err := io.WriteString(writer, `{"method":"host.context","payload":{}}`+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	request()
	if !replies.Scan() || !strings.Contains(replies.Text(), `"status":200`) {
		t.Fatalf("initial guest request rejected: %v %s", replies.Err(), replies.Text())
	}
	// Same version AND same permissions: this is still a new install.
	samePackage := examplePluginPayload(t, `["storage","controller"]`)
	if _, err := manager.Install(samePackage, []string{"storage", "controller"}); err != nil {
		t.Fatal(err)
	}
	request()
	if !replies.Scan() || !strings.Contains(replies.Text(), `"status":403`) {
		t.Fatalf("replaced package retained old broker: %v %s", replies.Err(), replies.Text())
	}
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("session did not terminate after reinstall")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("session stayed active after reinstall")
	}
}

func TestQtGuestIPCRevokesIdleAppWithoutAnotherSDKRequest(t *testing.T) {
	// A malicious QML app can stop calling the SDK while keeping its
	// compositor window alive. Revocation must close the guest pipe anyway.
	a, manager := sdkTestFixture(t, []string{"controller", "audio"})
	requestReader, requestWriter := io.Pipe()
	responseReader, responseWriter := io.Pipe()
	defer requestWriter.Close()
	defer responseReader.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.serveQtGuestIPC(ctx, requestReader, responseWriter,
			manager, "community.tictactoe")
		_ = responseWriter.Close()
	}()
	if _, err := io.WriteString(requestWriter,
		"{\"method\":\"host.context\",\"payload\":{}}\n"); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(responseReader)
	if !scanner.Scan() || !strings.Contains(scanner.Text(), "\"status\":200") {
		t.Fatalf("initial guest IPC failed: %v %s", scanner.Err(), scanner.Text())
	}
	// No more SDK requests after this point.
	if err := manager.SetEnabled("community.tictactoe", false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("idle guest stayed authorized after disabling app")
		}
	case <-time.After(2500 * time.Millisecond):
		t.Fatal("idle guest session did not revoke within watchdog deadline")
	}
}


func TestQtGuestIPCRevokesIdlePermissionWithoutFurtherSDKRequests(t *testing.T) {
    // Revoking a permission while a Qt guest has stopped sending requests
    // must invalidate the independently monitored session.
    a,manager:=sdkTestFixture(t,[]string{"controller","audio"})
    input,writer:=io.Pipe()
    output,outputWriter:=io.Pipe()
    defer writer.Close()
    defer output.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),4*time.Second)
    defer cancel()
    done:=make(chan error,1)
    go func(){
        done<-a.serveQtGuestIPC(ctx,input,outputWriter,manager,"community.tictactoe")
        _=outputWriter.Close()
    }()
    if _,err:=io.WriteString(writer,"{\"method\":\"host.context\",\"payload\":{}}\n");err!=nil{
        t.Fatal(err)
    }
    reader:=bufio.NewScanner(output)
    if !reader.Scan() || !strings.Contains(reader.Text(), "\"status\":200") {
        t.Fatalf("guest did not start: %v %s",reader.Err(),reader.Text())
    }
    // This is an authenticated owner's grant mutation, not a child request.
    if _,err:=manager.AppPermissionGrantsSet("community.tictactoe","controller",false);err!=nil{
        t.Fatal(err)
    }
    select{
    case err:=<-done:
        if err==nil{t.Fatal("session continued after grant revocation")}
    case <-time.After(2500*time.Millisecond):
        t.Fatal("idle Qt guest did not revoke after permission switch")
    }
}
