package audio

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fakeRequest is what the fake server decodes from each client-sent mpv
// IPC JSON line (a get_property/set_property command plus its request_id).
type fakeRequest struct {
	Command   []any `json:"command"`
	RequestID int   `json:"request_id"`
}

// countingConn wraps a net.Conn and counts Write calls -- the metric
// HW-OPT-001 cares about: one write per get_property today (call()), one
// write for a whole Snapshot batch after the fix.
type countingConn struct {
	net.Conn
	writes int32
}

func (c *countingConn) Write(b []byte) (int, error) {
	atomic.AddInt32(&c.writes, 1)
	return c.Conn.Write(b)
}
func (c *countingConn) writeCount() int { return int(atomic.LoadInt32(&c.writes)) }

// newFakeMPVConn starts a one-shot unix-socket fake mpv IPC server, accepts
// exactly one client connection, hands every decoded client request to
// handle (running on the server goroutine), and returns an *MPV wired
// directly to a counting client connection -- bypassing Load()/the real
// mpv binary entirely, so these tests are fast, deterministic and can
// simulate mpv behavior Load() can't easily provoke on demand (event
// interleaving, out-of-order replies, a response that never arrives,
// malformed JSON). handle writes zero or more raw lines via rawWrite and/or
// decodes further requests itself; the server loop still owns decoding
// client requests, calling handle once per decoded request.
func newFakeMPVConn(t *testing.T, handle func(rawWrite func(v any), req fakeRequest)) (*MPV, *countingConn) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "mpv.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec := json.NewDecoder(conn)
		enc := json.NewEncoder(conn)
		var encMu sync.Mutex
		rawWrite := func(v any) {
			encMu.Lock()
			defer encMu.Unlock()
			_ = enc.Encode(v)
		}
		for {
			var req fakeRequest
			if err := dec.Decode(&req); err != nil {
				return
			}
			handle(rawWrite, req)
		}
	}()
	rawConn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rawConn.Close() })
	cc := &countingConn{Conn: rawConn}
	m := &MPV{conn: cc, decoder: json.NewDecoder(cc)}
	return m, cc
}

// propertyName extracts the get_property/set_property target name from a
// decoded request's command array, e.g. ["get_property","time-pos"] -> "time-pos".
func (r fakeRequest) propertyName() string {
	if len(r.Command) < 2 {
		return ""
	}
	name, _ := r.Command[1].(string)
	return name
}

// defaultFakeResponses is a representative local-file-like property set: all
// four mandatory properties resolve, but none of the three ICY/StreamTitle
// metadata keys exist (exactly mpv's real behavior for a local file without
// stream metadata) -- the worst case for icyTitle's fallback chain and
// therefore the most IPC-expensive realistic Snapshot() case.
func defaultFakeResponses() map[string]any {
	return map[string]any{
		"time-pos":    12.5,
		"duration":    180.0,
		"pause":       false,
		"eof-reached": false,
	}
}

func fakeHandlerFromMap(responses map[string]any) func(func(any), fakeRequest) {
	return func(rawWrite func(any), req fakeRequest) {
		name := req.propertyName()
		val, ok := responses[name]
		if !ok {
			rawWrite(map[string]any{"request_id": req.RequestID, "error": "property unavailable"})
			return
		}
		rawWrite(map[string]any{"request_id": req.RequestID, "error": "success", "data": val})
	}
}

// TestSnapshotIPCWriteCount_Baseline is HW-OPT-001's pre-fix measurement: it
// proves exactly how many separate IPC writes one Snapshot() call performs
// against the real property set today (4 mandatory + up to 3 ICY fallbacks),
// for a local-file-like backend (no ICY metadata at all -- the worst case).
// This assertion is deliberately updated alongside the batching fix in
// mpv.go (see callBatch) -- this test's job is to make the before/after
// difference verifiable, not to freeze the old per-property-write behavior
// forever.
func TestSnapshotIPCWriteCount_Baseline(t *testing.T) {
	m, cc := newFakeMPVConn(t, fakeHandlerFromMap(defaultFakeResponses()))
	s, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if s.Position != 12.5 || s.Duration != 180 || s.Paused || s.Ended || s.NowPlaying != "" {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
	t.Logf("HW-OPT-001 baseline: local-file Snapshot() performed %d conn.Write call(s)", cc.writeCount())
}

// TestSnapshotIPCWriteCount_RadioWithICY is the same measurement for a radio
// stream that does send ICY StreamTitle metadata -- icyTitle's best case
// (first lookup succeeds, no fallback queries needed today).
func TestSnapshotIPCWriteCount_RadioWithICY(t *testing.T) {
	responses := defaultFakeResponses()
	responses["icy-title"] = "Artist - Song"
	m, cc := newFakeMPVConn(t, fakeHandlerFromMap(responses))
	s, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if s.NowPlaying != "Artist - Song" {
		t.Fatalf("unexpected NowPlaying: %+v", s)
	}
	t.Logf("HW-OPT-001 baseline: radio-with-ICY Snapshot() performed %d conn.Write call(s)", cc.writeCount())
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(p * float64(len(sorted)-1))
	return sorted[idx]
}

// runSnapshotTimingSeries drives n sequential Snapshot() calls against a
// fresh fake connection per n (a real Load() cycle also gets a fresh conn
// per track, so this matches real usage) and reports median/p95/p99/min/max
// -- HW-OPT-001 section 3's unit-level baseline/after measurement.
func runSnapshotTimingSeries(t *testing.T, n int) (durations []time.Duration, writes int, total time.Duration) {
	t.Helper()
	m, cc := newFakeMPVConn(t, fakeHandlerFromMap(defaultFakeResponses()))
	durations = make([]time.Duration, 0, n)
	start := time.Now()
	for i := 0; i < n; i++ {
		s0 := time.Now()
		if _, err := m.Snapshot(); err != nil {
			t.Fatalf("Snapshot #%d: %v", i, err)
		}
		durations = append(durations, time.Since(s0))
	}
	total = time.Since(start)
	writes = cc.writeCount()
	return durations, writes, total
}

func logTimingSeries(t *testing.T, label string, n int, durations []time.Duration, writes int, total time.Duration) {
	t.Helper()
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	median := percentile(sorted, 0.50)
	p95 := percentile(sorted, 0.95)
	p99 := percentile(sorted, 0.99)
	if writes < 0 {
		t.Logf("%s n=%d total=%v median=%v p95=%v p99=%v min=%v max=%v",
			label, n, total, median, p95, p99, sorted[0], sorted[len(sorted)-1])
		return
	}
	t.Logf("%s n=%d writes_total=%d writes_per_snapshot=%.2f total=%v median=%v p95=%v p99=%v min=%v max=%v",
		label, n, writes, float64(writes)/float64(n), total, median, p95, p99, sorted[0], sorted[len(sorted)-1])
}

func TestSnapshotTiming_100(t *testing.T) {
	d, w, total := runSnapshotTimingSeries(t, 100)
	logTimingSeries(t, "HW-OPT-001 fake-IPC", 100, d, w, total)
}

func TestSnapshotTiming_1000(t *testing.T) {
	d, w, total := runSnapshotTimingSeries(t, 1000)
	logTimingSeries(t, "HW-OPT-001 fake-IPC", 1000, d, w, total)
}

// realWAV generates a short valid PCM WAV fixture, matching the pattern
// already used by mpv_test.go's real-mpv tests.
func realWAV(t *testing.T, seconds int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tone.wav")
	data := make([]byte, 44+8000*2*seconds)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 8000)
	binary.LittleEndian.PutUint32(data[28:], 16000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(len(data)-44))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSnapshotTiming_RealMPV is HW-OPT-001 section 3-B: the same
// median/p95/p99 measurement as the fake-IPC series, but against a real
// mpv process over its real Unix-socket IPC -- the fake server above has
// near-zero per-request latency (single in-process goroutine), so this is
// what actually bounds real-world Snapshot() cost: real process scheduling
// and real socket syscalls on this host.
func TestSnapshotTiming_RealMPV(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed; real-mpv timing must be verified where mpv is available")
	}
	path := realWAV(t, 30)
	m := &MPV{NullOutput: true}
	defer m.Close()
	if err := m.Load(context.Background(), path, 20); err != nil {
		t.Fatal(err)
	}
	const n = 1000
	durations := make([]time.Duration, 0, n)
	start := time.Now()
	for i := 0; i < n; i++ {
		s0 := time.Now()
		if _, err := m.Snapshot(); err != nil {
			t.Fatalf("Snapshot #%d: %v", i, err)
		}
		durations = append(durations, time.Since(s0))
	}
	total := time.Since(start)
	logTimingSeries(t, "HW-OPT-001 real-mpv idle-ish", n, durations, -1, total)
}

// BenchmarkSnapshot drives Go's own bench loop (go test -bench -benchmem)
// against the fake server for an allocation/throughput comparison before vs
// after batching (HW-OPT-001 section 21/23).
func BenchmarkSnapshot(b *testing.B) {
	socket := filepath.Join(b.TempDir(), "mpv.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		b.Fatal(err)
	}
	defer listener.Close()
	responses := defaultFakeResponses()
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec := json.NewDecoder(conn)
		enc := json.NewEncoder(conn)
		for {
			var req fakeRequest
			if err := dec.Decode(&req); err != nil {
				return
			}
			name := req.propertyName()
			val, ok := responses[name]
			if !ok {
				_ = enc.Encode(map[string]any{"request_id": req.RequestID, "error": "property unavailable"})
				continue
			}
			_ = enc.Encode(map[string]any{"request_id": req.RequestID, "error": "success", "data": val})
		}
	}()
	rawConn, err := net.Dial("unix", socket)
	if err != nil {
		b.Fatal(err)
	}
	defer rawConn.Close()
	m := &MPV{conn: rawConn, decoder: json.NewDecoder(rawConn)}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := m.Snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}

// startRawFakeMPV starts a one-shot unix-socket fake server and hands back
// both the *MPV (wired to the client side) and the raw accepted server-side
// net.Conn, for the batch-level tests below (HW-OPT-001 sections 17-20)
// that need full control over response ordering/timing/content rather than
// the generic per-request dispatcher newFakeMPVConn provides.
func startRawFakeMPV(t *testing.T) (m *MPV, serverConn net.Conn) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "mpv.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- conn
	}()
	clientConn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientConn.Close() })
	sc, ok := <-accepted
	if !ok {
		t.Fatal("fake mpv server did not accept connection")
	}
	t.Cleanup(func() { _ = sc.Close() })
	m = &MPV{conn: clientConn, decoder: json.NewDecoder(clientConn)}
	return m, sc
}

// callBatchOutcome carries a callBatch() result across a goroutine boundary
// for the tests below that must bound how long they wait on it.
type callBatchOutcome struct {
	errs []error
	err  error
}

// TestCallBatch_EventsAndOutOfOrderResponses is HW-OPT-001 section 17's
// explicit scenario: three requests (pause, time-pos, duration) answered
// out of order with an event spliced in between (responses: 3, event, 1,
// 2). callBatch must still map every reply to the correct property purely
// by request_id, regardless of arrival order -- it must never assume "the
// Nth next line is the Nth request's reply."
func TestCallBatch_EventsAndOutOfOrderResponses(t *testing.T) {
	m, serverConn := startRawFakeMPV(t)
	serverDec := json.NewDecoder(serverConn)
	serverEnc := json.NewEncoder(serverConn)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var reqs [3]fakeRequest
		for i := range reqs {
			if err := serverDec.Decode(&reqs[i]); err != nil {
				return
			}
		}
		// reqs[0]=pause, reqs[1]=time-pos, reqs[2]=duration in client send
		// order. Deliberately respond 3, event, 1, 2.
		_ = serverEnc.Encode(map[string]any{"request_id": reqs[2].RequestID, "error": "success", "data": 180.0})
		_ = serverEnc.Encode(map[string]any{"event": "property-change", "id": 99})
		_ = serverEnc.Encode(map[string]any{"request_id": reqs[0].RequestID, "error": "success", "data": false})
		_ = serverEnc.Encode(map[string]any{"request_id": reqs[1].RequestID, "error": "success", "data": 12.5})
	}()
	var pause bool
	var timePos, duration float64
	errs, batchErr := m.callBatch([]batchReq{
		{[]any{"get_property", "pause"}, &pause},
		{[]any{"get_property", "time-pos"}, &timePos},
		{[]any{"get_property", "duration"}, &duration},
	})
	<-done
	if batchErr != nil {
		t.Fatalf("callBatch: %v", batchErr)
	}
	for i, e := range errs {
		if e != nil {
			t.Fatalf("errs[%d]: %v", i, e)
		}
	}
	if pause != false || timePos != 12.5 || duration != 180.0 {
		t.Fatalf("mismapped responses: pause=%v timePos=%v duration=%v", pause, timePos, duration)
	}
}

// TestCallBatch_MissingResponseTimesOutWithoutHang is HW-OPT-001 section 18:
// one of two expected replies never arrives. callBatch must still return
// (bounded by its own ~2s shared deadline), not hang forever -- a hang here
// would permanently wedge backendMu (HW-001) and freeze the whole
// controller, not just one Snapshot call.
func TestCallBatch_MissingResponseTimesOutWithoutHang(t *testing.T) {
	m, serverConn := startRawFakeMPV(t)
	serverDec := json.NewDecoder(serverConn)
	serverEnc := json.NewEncoder(serverConn)
	go func() {
		var req1, req2 fakeRequest
		_ = serverDec.Decode(&req1)
		_ = serverDec.Decode(&req2)
		// Only answer the first request; the second's reply never arrives.
		_ = serverEnc.Encode(map[string]any{"request_id": req1.RequestID, "error": "success", "data": 1.0})
	}()
	var a, b float64
	start := time.Now()
	resultCh := make(chan callBatchOutcome, 1)
	go func() {
		errs, err := m.callBatch([]batchReq{
			{[]any{"get_property", "a"}, &a},
			{[]any{"get_property", "b"}, &b},
		})
		resultCh <- callBatchOutcome{errs, err}
	}()
	select {
	case res := <-resultCh:
		elapsed := time.Since(start)
		if res.err == nil {
			t.Fatal("expected a timeout/transport error for the missing response, got nil")
		}
		if elapsed < 1500*time.Millisecond || elapsed > 4*time.Second {
			t.Fatalf("expected the ~2s shared batch deadline to bound this, got %v", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callBatch hung past its own deadline -- backendMu would be stuck forever behind this")
	}
}

// TestCallBatch_MalformedResponseNoPanic is HW-OPT-001 section 19: a
// malformed (non-JSON) line arrives instead of a reply. callBatch must
// return a clean error, never panic.
func TestCallBatch_MalformedResponseNoPanic(t *testing.T) {
	m, serverConn := startRawFakeMPV(t)
	serverDec := json.NewDecoder(serverConn)
	go func() {
		var req fakeRequest
		_ = serverDec.Decode(&req)
		_, _ = serverConn.Write([]byte("{not valid json!!\n"))
	}()
	var v float64
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("callBatch panicked on a malformed response: %v", r)
		}
	}()
	_, err := m.callBatch([]batchReq{{[]any{"get_property", "x"}, &v}})
	if err == nil {
		t.Fatal("expected an error for a malformed response line")
	}
}

// TestCallBatch_EventFloodTerminates is HW-OPT-001 section 20: many events
// arrive before the real reply. callBatch must drain them and terminate
// quickly, not loop unbounded or require its own deadline to fire.
func TestCallBatch_EventFloodTerminates(t *testing.T) {
	m, serverConn := startRawFakeMPV(t)
	serverDec := json.NewDecoder(serverConn)
	serverEnc := json.NewEncoder(serverConn)
	go func() {
		var req fakeRequest
		_ = serverDec.Decode(&req)
		for i := 0; i < 500; i++ {
			_ = serverEnc.Encode(map[string]any{"event": "tick", "id": i})
		}
		_ = serverEnc.Encode(map[string]any{"request_id": req.RequestID, "error": "success", "data": 42.0})
	}()
	var v float64
	start := time.Now()
	_, err := m.callBatch([]batchReq{{[]any{"get_property", "x"}, &v}})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("callBatch: %v", err)
	}
	if v != 42.0 {
		t.Fatalf("expected 42.0, got %v", v)
	}
	if elapsed > time.Second {
		t.Fatalf("500 events took unexpectedly long to drain: %v", elapsed)
	}
}

// TestSnapshot_MandatoryPropertyFailureAbortsWithCorrectName is HW-OPT-001
// section 11: today's semantics (a mandatory property's mpv-level error
// aborts the whole Snapshot, naming that property) must survive batching
// unchanged, even though all four mandatory properties are now requested
// unconditionally in the same write instead of stopping at the first one.
func TestSnapshot_MandatoryPropertyFailureAbortsWithCorrectName(t *testing.T) {
	responses := defaultFakeResponses()
	delete(responses, "duration")
	m, _ := newFakeMPVConn(t, fakeHandlerFromMap(responses))
	_, err := m.Snapshot()
	if err == nil {
		t.Fatal("expected Snapshot to fail when a mandatory property errors")
	}
	if !strings.Contains(err.Error(), "duration") {
		t.Fatalf("expected the error to name the failing property %q, got: %v", "duration", err)
	}
}

// TestSnapshot_ICYBestEffortToleratesAllFailures is HW-OPT-001 section 11's
// other half: the three ICY/StreamTitle fallback queries are best-effort --
// none of them failing may fail the Snapshot, NowPlaying just stays empty.
func TestSnapshot_ICYBestEffortToleratesAllFailures(t *testing.T) {
	m, _ := newFakeMPVConn(t, fakeHandlerFromMap(defaultFakeResponses()))
	s, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot must tolerate all-missing ICY metadata, got: %v", err)
	}
	if s.NowPlaying != "" {
		t.Fatalf("expected empty NowPlaying, got %q", s.NowPlaying)
	}
}

// TestSnapshotReportsStreamWaitingForData: paused-for-cache becomes
// Snapshot.Buffering, and an mpv without the property (it is unavailable
// before a file is loaded) never fails the snapshot.
func TestSnapshotReportsStreamWaitingForData(t *testing.T) {
	responses := defaultFakeResponses()
	responses["paused-for-cache"] = true
	m, _ := newFakeMPVConn(t, fakeHandlerFromMap(responses))
	s, err := m.Snapshot()
	if err != nil || !s.Buffering {
		t.Fatalf("waiting stream: %+v, %v", s, err)
	}
	m, _ = newFakeMPVConn(t, fakeHandlerFromMap(defaultFakeResponses()))
	s, err = m.Snapshot()
	if err != nil || s.Buffering {
		t.Fatalf("without paused-for-cache: %+v, %v", s, err)
	}
}
