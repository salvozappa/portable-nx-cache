//go:build e2e && !windows

// Package e2e runs the portable-nx-cache server binary as a separate process
// and tests it over HTTP and with real Nx builds.
//
// Run it with:
//
//	go test -tags e2e -count=1 -timeout 15m -v ./e2e/
//
// Environment variables:
//
//   - E2E_SERVER_BIN: use this server binary instead of building one from
//     ./cmd/nx-remote-cache.
//   - E2E_SKIP_NX=1: skip the tests that run Nx (E1, E13), so that
//     e2e/nx-workspace/node_modules isn't needed.
//   - E2E_LOG_DIR: write each test's server log to
//     $E2E_LOG_DIR/<TestName>/server.log instead of a temporary directory.
//     A relative path is relative to the repository root.
package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	testToken = "e2e-test-token"
	mib       = 1024 * 1024

	readyPollInterval = 100 * time.Millisecond
	readyTimeout      = 30 * time.Second
	stopTimeout       = 10 * time.Second
	nxTimeout         = 5 * time.Minute
)

var (
	// repoRoot is the repository root (the parent of this package's directory).
	repoRoot string
	// serverBin is the server binary under test.
	serverBin string
	// fixtureDir is the Nx fixture workspace, e2e/nx-workspace.
	fixtureDir string
	// skipNx is true when E2E_SKIP_NX=1.
	skipNx bool
	// logRoot is the absolute E2E_LOG_DIR, or "" if it isn't set.
	logRoot string

	httpClient = &http.Client{Timeout: 2 * time.Minute}
)

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	repoRoot = filepath.Dir(wd)
	fixtureDir = filepath.Join(wd, "nx-workspace")
	skipNx = os.Getenv("E2E_SKIP_NX") == "1"

	if dir := os.Getenv("E2E_LOG_DIR"); dir != "" {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(repoRoot, dir)
		}
		logRoot = dir
	}

	if !skipNx {
		if _, err := os.Stat(filepath.Join(fixtureDir, "node_modules")); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: e2e/nx-workspace/node_modules is missing: run `npm ci` in e2e/nx-workspace (or set E2E_SKIP_NX=1 to skip the Nx tests)")
			return 1
		}
	}

	if bin := os.Getenv("E2E_SERVER_BIN"); bin != "" {
		abs, err := filepath.Abs(bin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e:", err)
			return 1
		}
		if _, err := os.Stat(abs); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: E2E_SERVER_BIN: %v\n", err)
			return 1
		}
		serverBin = abs
		fmt.Fprintf(os.Stderr, "e2e: using server binary %s\n", serverBin)
	} else {
		tmp, err := os.MkdirTemp("", "portable-nx-cache-e2e-bin-")
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e:", err)
			return 1
		}
		defer os.RemoveAll(tmp)
		serverBin = filepath.Join(tmp, "portable-nx-cache")
		build := exec.Command("go", "build", "-o", serverBin, "./cmd/nx-remote-cache")
		build.Dir = repoRoot
		build.Stdout = os.Stderr
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: building the server failed: %v\n", err)
			return 1
		}
	}

	return m.Run()
}

// ---------------------------------------------------------------------------
// Server process helpers
// ---------------------------------------------------------------------------

// serverOpts configures startServer.
type serverOpts struct {
	// dir is the cache directory; empty means a new t.TempDir().
	dir string
	// env holds extra KEY=VALUE variables for the server.
	env []string
}

// serverProc is a running (or stopped) server process.
type serverProc struct {
	t       *testing.T
	opts    serverOpts
	url     string
	logPath string

	cmd  *exec.Cmd
	done chan struct{} // closed when cmd.Wait returns
}

// freePort returns a TCP port on 127.0.0.1 that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freePort: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// logDir returns the directory for the current test's server log.
func logDir(t *testing.T) string {
	t.Helper()
	if logRoot == "" {
		return t.TempDir()
	}
	dir := filepath.Join(logRoot, t.Name())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("creating log directory: %v", err)
	}
	return dir
}

// startServer starts the server binary and waits until GET /ready answers 200.
// It registers cleanups that kill the process and print its log if the test
// failed.
func startServer(t *testing.T, opts serverOpts) *serverProc {
	t.Helper()
	if opts.dir == "" {
		opts.dir = t.TempDir()
	}
	s := &serverProc{
		t:       t,
		opts:    opts,
		logPath: filepath.Join(logDir(t), "server.log"),
	}
	// Truncate the log of an earlier run in the same E2E_LOG_DIR.
	if err := os.WriteFile(s.logPath, nil, 0o644); err != nil {
		t.Fatalf("creating server log: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("server log (%s):\n%s", s.logPath, s.log())
		}
	})
	t.Cleanup(s.kill)
	s.launch()
	return s
}

// launch starts a new process with s.opts and waits for it to be ready.
func (s *serverProc) launch() {
	t := s.t
	t.Helper()

	port := freePort(t)
	s.url = fmt.Sprintf("http://127.0.0.1:%d", port)

	logFile, err := os.OpenFile(s.logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("opening server log: %v", err)
	}
	defer logFile.Close() // the child process has its own copy

	env := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PORTABLE_NX_CACHE_") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"PORTABLE_NX_CACHE_TOKEN="+testToken,
		"PORTABLE_NX_CACHE_PORT="+strconv.Itoa(port),
		"PORTABLE_NX_CACHE_DIR="+s.opts.dir,
	)
	env = append(env, s.opts.env...)

	cmd := exec.Command(serverBin)
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting server: %v", err)
	}
	s.cmd = cmd
	s.done = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()

	deadline := time.Now().Add(readyTimeout)
	for {
		select {
		case <-s.done:
			t.Fatalf("server exited before it was ready: %v", cmd.ProcessState)
		default:
		}
		resp, err := httpClient.Get(s.url + "/ready")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server not ready after %v (last error: %v)", readyTimeout, err)
		}
		time.Sleep(readyPollInterval)
	}
}

// exited reports whether the current process has exited.
func (s *serverProc) exited() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// kill kills the process if it is still running and waits for it.
func (s *serverProc) kill() {
	if s.cmd == nil || s.exited() {
		return
	}
	_ = s.cmd.Process.Kill()
	select {
	case <-s.done:
	case <-time.After(stopTimeout):
		s.t.Errorf("server did not exit within %v after SIGKILL", stopTimeout)
	}
}

// stop sends sig and waits up to 10 s for the process to exit. The exit code
// is -1 if the process was ended by a signal.
func (s *serverProc) stop(sig syscall.Signal) (exitCode int, err error) {
	if s.exited() {
		return s.cmd.ProcessState.ExitCode(), errors.New("server had already exited")
	}
	if err := s.cmd.Process.Signal(sig); err != nil {
		return 0, fmt.Errorf("sending %v: %w", sig, err)
	}
	select {
	case <-s.done:
		return s.cmd.ProcessState.ExitCode(), nil
	case <-time.After(stopTimeout):
		return 0, fmt.Errorf("server did not exit within %v after %v", stopTimeout, sig)
	}
}

// restart starts a new process with the same options and cache directory.
// The previous process must have exited.
func (s *serverProc) restart(t *testing.T) {
	t.Helper()
	if !s.exited() {
		t.Fatalf("restart: the previous server process is still running")
	}
	s.launch()
}

// log returns the server log so far.
func (s *serverProc) log() string {
	data, err := os.ReadFile(s.logPath)
	if err != nil {
		return fmt.Sprintf("(reading server log: %v)", err)
	}
	return string(data)
}

// ---------------------------------------------------------------------------
// HTTP helpers
// ---------------------------------------------------------------------------

// doRequest sends a request with the test token and returns status and body.
// It is safe to call from any goroutine.
func doRequest(method, url string, body io.Reader, contentLength int64) (int, []byte, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.ContentLength = contentLength
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, data, err
}

func cacheURL(srv *serverProc, hash string) string {
	return srv.url + "/v1/cache/" + hash
}

// put uploads body to hash and returns the status and response body.
func put(t *testing.T, srv *serverProc, hash string, body []byte) (int, []byte) {
	t.Helper()
	status, resp, err := doRequest(http.MethodPut, cacheURL(srv, hash), bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("PUT %s: %v", hash, err)
	}
	return status, resp
}

// get downloads hash and returns the status and response body.
func get(t *testing.T, srv *serverProc, hash string) (int, []byte) {
	t.Helper()
	status, resp, err := doRequest(http.MethodGet, cacheURL(srv, hash), nil, 0)
	if err != nil {
		t.Fatalf("GET %s: %v", hash, err)
	}
	return status, resp
}

// expectStatus fails the test if got != want.
func expectStatus(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s: status %d, want %d", what, got, want)
	}
}

// expectArtifact GETs hash and checks that it answers 200 with want.
func expectArtifact(t *testing.T, srv *serverProc, hash string, want []byte) {
	t.Helper()
	status, got := get(t, srv, hash)
	if status != http.StatusOK {
		t.Errorf("GET %s: status %d, want 200", hash, status)
		return
	}
	if !bytes.Equal(got, want) {
		t.Errorf("GET %s: got %d bytes that differ from the %d uploaded", hash, len(got), len(want))
	}
}

// expectMissing GETs hash and checks that it answers 404.
func expectMissing(t *testing.T, srv *serverProc, hash string) {
	t.Helper()
	status, _ := get(t, srv, hash)
	expectStatus(t, "GET "+hash, status, http.StatusNotFound)
}

// ---------------------------------------------------------------------------
// File system helpers
// ---------------------------------------------------------------------------

// listDir returns the names of the entries in dir, sorted.
func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// uploadTempFiles returns the names of the .upload-* files in dir.
func uploadTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, name := range listDir(t, dir) {
		if strings.HasPrefix(name, ".upload-") {
			out = append(out, name)
		}
	}
	return out
}

// expectNoUploadTempFiles fails the test if dir has .upload-* files.
func expectNoUploadTempFiles(t *testing.T, dir string) {
	t.Helper()
	if files := uploadTempFiles(t, dir); len(files) > 0 {
		t.Errorf("cache directory has temporary upload files: %v", files)
	}
}

// writeArtifact writes an artifact file directly into the cache directory and
// sets its modification time.
func writeArtifact(t *testing.T, dir, hash string, data []byte, modTime time.Time) {
	t.Helper()
	path := filepath.Join(dir, hash)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("setting times of %s: %v", path, err)
	}
}

// fileExists reports whether path exists.
func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	t.Fatalf("stat %s: %v", path, err)
	return false
}

// artifactBytes returns the total size of the regular, non-hidden files in dir.
func artifactBytes(t *testing.T, dir string) int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	var total int64
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			t.Fatalf("stat %s: %v", e.Name(), err)
		}
		total += info.Size()
	}
	return total
}

func filled(n int, b byte) []byte {
	return bytes.Repeat([]byte{b}, n)
}

// logHasField reports whether a line of log has the slog text field key=value.
func logHasField(log, key, value string) bool {
	re := regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(key+"="+value) + `(\s|$)`)
	for _, line := range strings.Split(log, "\n") {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Nx helpers
// ---------------------------------------------------------------------------

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// stripANSI removes ANSI escape sequences (colours, cursor movement).
func stripANSI(s string) string {
	return ansiRE.ReplaceAllString(s, "")
}

// nxEnv returns the environment for running Nx against srv.
func nxEnv(srv *serverProc) []string {
	return append(os.Environ(),
		"CI=true",
		"NX_DAEMON=false",
		"NX_NO_CLOUD=true",
		"NX_SELF_HOSTED_REMOTE_CACHE_SERVER="+srv.url,
		"NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN="+testToken,
	)
}

// runNx runs the workspace's own nx binary in dir and returns its combined
// output without ANSI codes. It fails the test if nx exits with an error.
func runNx(t *testing.T, srv *serverProc, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), nxTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "node_modules", ".bin", "nx"), args...)
	cmd.Dir = dir
	cmd.Env = nxEnv(srv)
	out, err := cmd.CombinedOutput()
	clean := stripANSI(string(out))
	if err != nil {
		t.Fatalf("nx %s in %s: %v\n%s", strings.Join(args, " "), dir, err, clean)
	}
	return clean
}

func requireNx(t *testing.T) {
	t.Helper()
	if skipNx {
		t.Skip("E2E_SKIP_NX=1")
	}
}

// Strings printed by Nx 22.7.12 (checked against its real output).
const (
	nxCacheReadMsg = "Nx read the output from the cache"
	nxRemoteTag    = "[remote cache]"
)

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

// E1: the fixture workspace builds, uploads its outputs, and after nx reset
// (which clears the local cache) reads them back from the server.
func TestE01_NxRoundTrip(t *testing.T) {
	requireNx(t)
	srv := startServer(t, serverOpts{})

	runNx(t, srv, fixtureDir, "reset")
	out1 := runNx(t, srv, fixtureDir, "run-many", "--target=build")
	t.Logf("first build:\n%s", out1)
	if strings.Contains(out1, nxCacheReadMsg) {
		t.Errorf("first build read from the cache, want a build without cache hits")
	}

	runNx(t, srv, fixtureDir, "reset")
	out2 := runNx(t, srv, fixtureDir, "run-many", "--target=build")
	t.Logf("second build:\n%s", out2)
	if !strings.Contains(out2, nxCacheReadMsg) {
		t.Errorf("second build output lacks %q", nxCacheReadMsg)
	}
	if !strings.Contains(out2, nxRemoteTag) {
		t.Errorf("second build output lacks %q: the hits didn't come from the remote cache", nxRemoteTag)
	}
}

// E2: four different artifacts uploaded and downloaded in parallel.
func TestE02_ParallelUploads(t *testing.T) {
	srv := startServer(t, serverOpts{})

	hashes := []string{"c0000000", "c0000001", "c0000002", "c0000003"}
	data := make([][]byte, len(hashes))
	for i := range hashes {
		data[i] = filled(mib, byte('A'+i))
	}

	statuses := make([]int, len(hashes))
	errs := make([]error, len(hashes))
	var wg sync.WaitGroup
	for i, h := range hashes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], _, errs[i] = doRequest(http.MethodPut, cacheURL(srv, h), bytes.NewReader(data[i]), int64(len(data[i])))
		}()
	}
	wg.Wait()
	for i, h := range hashes {
		if errs[i] != nil {
			t.Fatalf("PUT %s: %v", h, errs[i])
		}
		expectStatus(t, "PUT "+h, statuses[i], http.StatusOK)
	}

	bodies := make([][]byte, len(hashes))
	for i, h := range hashes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], bodies[i], errs[i] = doRequest(http.MethodGet, cacheURL(srv, h), nil, 0)
		}()
	}
	wg.Wait()
	for i, h := range hashes {
		if errs[i] != nil {
			t.Fatalf("GET %s: %v", h, errs[i])
		}
		expectStatus(t, "GET "+h, statuses[i], http.StatusOK)
		if !bytes.Equal(bodies[i], data[i]) {
			t.Errorf("GET %s: body differs from the upload (%d bytes)", h, len(bodies[i]))
		}
	}
}

// E3: eight uploads of one hash that overlap: exactly one 200, seven 409.
//
// To make the overlap deterministic, every request sends its headers first
// and its body only after all eight have sent their headers and the server
// has had time to start handling them. A server that checks for an existing
// artifact before reading the body and writes it afterwards lets all eight
// through.
func TestE03_ParallelUploadsSameHash(t *testing.T) {
	srv := startServer(t, serverOpts{})

	const n = 8
	const hash = "c0ffee00"
	data := filled(1024, 0xc0)

	var headersSent sync.WaitGroup
	headersSent.Add(n)
	writers := make([]*io.PipeWriter, n)
	statuses := make([]int, n)
	errs := make([]error, n)
	var done sync.WaitGroup
	for i := range n {
		pr, pw := io.Pipe()
		writers[i] = pw
		req, err := http.NewRequest(http.MethodPut, cacheURL(srv, hash), pr)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = int64(len(data))
		req.Header.Set("Authorization", "Bearer "+testToken)
		var once sync.Once
		trace := &httptrace.ClientTrace{WroteHeaders: func() { once.Do(headersSent.Done) }}
		req = req.WithContext(httptrace.WithClientTrace(context.Background(), trace))

		done.Add(1)
		go func() {
			defer done.Done()
			resp, err := httpClient.Do(req)
			if err != nil {
				errs[i] = err
				once.Do(headersSent.Done)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			statuses[i] = resp.StatusCode
		}()
	}

	waitCh := make(chan struct{})
	go func() { headersSent.Wait(); close(waitCh) }()
	select {
	case <-waitCh:
	case <-time.After(30 * time.Second):
		t.Fatal("requests did not send their headers within 30 s")
	}
	// Give the server time to start handling all eight requests.
	time.Sleep(300 * time.Millisecond)

	for _, pw := range writers {
		go func() {
			_, err := pw.Write(data)
			pw.CloseWithError(err)
		}()
	}
	done.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("PUT %d: %v", i, err)
		}
	}
	sorted := slices.Clone(statuses)
	slices.Sort(sorted)
	want := []int{200, 409, 409, 409, 409, 409, 409, 409}
	if !slices.Equal(sorted, want) {
		t.Errorf("sorted statuses = %v, want %v", sorted, want)
	}
	expectArtifact(t, srv, hash, data)
}

// E4: a 16 MiB artifact survives the round trip byte for byte.
func TestE04_LargeArtifact(t *testing.T) {
	srv := startServer(t, serverOpts{})
	data := filled(16*mib, 0x5a)
	status, _ := put(t, srv, "1a2b3c4d", data)
	expectStatus(t, "PUT 1a2b3c4d", status, http.StatusOK)
	expectArtifact(t, srv, "1a2b3c4d", data)
}

// E5: uploads above the size limit get 413 with Content-Length and with
// chunked encoding; an upload of exactly the limit succeeds.
func TestE05_SizeLimit(t *testing.T) {
	dir := t.TempDir()
	srv := startServer(t, serverOpts{dir: dir, env: []string{"PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE=1MB"}})
	const hash = "5e5e5e5e"
	tooBig := filled(mib+1, 0x55)

	// (a) Content-Length above the limit.
	status, _, err := doRequest(http.MethodPut, cacheURL(srv, hash), bytes.NewReader(tooBig), int64(len(tooBig)))
	if err != nil {
		t.Fatalf("PUT with Content-Length %d: %v", len(tooBig), err)
	}
	expectStatus(t, "PUT with Content-Length 1 MiB + 1", status, http.StatusRequestEntityTooLarge)

	// (b) The same size with chunked encoding.
	pr, pw := io.Pipe()
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		_, err := pw.Write(tooBig)
		pw.CloseWithError(err)
	}()
	status, _, err = doRequest(http.MethodPut, cacheURL(srv, hash), pr, -1)
	pr.CloseWithError(errors.New("request finished"))
	<-writeDone
	if err != nil {
		t.Fatalf("chunked PUT: %v", err)
	}
	expectStatus(t, "chunked PUT of 1 MiB + 1", status, http.StatusRequestEntityTooLarge)

	expectMissing(t, srv, hash)
	expectNoUploadTempFiles(t, dir)
	if fileExists(t, filepath.Join(dir, hash)) {
		t.Errorf("artifact file %s exists after rejected uploads", hash)
	}

	// (c) Exactly at the limit.
	exact := filled(mib, 0x56)
	status, _ = put(t, srv, hash, exact)
	expectStatus(t, "PUT of exactly 1 MiB", status, http.StatusOK)
	expectArtifact(t, srv, hash, exact)
}

// E6: invalid hashes and empty uploads get 400 and store nothing.
func TestE06_InvalidInput(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "cache")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t, serverOpts{dir: dir})
	parentBefore := listDir(t, parent)
	dirBefore := listDir(t, dir)

	paths := []string{
		"/v1/cache/xyz12345",
		"/v1/cache/1234567",
		"/v1/cache/" + strings.Repeat("a", 129),
		`/v1/cache/..%5C..%5Cevil0000`, // sent as written; the server decodes %5C to \
		"/v1/cache/12345678/extra",
	}
	for _, p := range paths {
		body := []byte("e2e invalid hash upload")
		status, resp, err := doRequest(http.MethodPut, srv.url+p, bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatalf("PUT %s: %v", p, err)
		}
		expectStatus(t, "PUT "+p, status, http.StatusBadRequest)
		if status == http.StatusBadRequest && !strings.Contains(string(resp), "Invalid hash format") {
			t.Errorf("PUT %s: body %q, want %q", p, resp, "Invalid hash format")
		}

		status, _, err = doRequest(http.MethodGet, srv.url+p, nil, 0)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		expectStatus(t, "GET "+p, status, http.StatusBadRequest)
	}

	const emptyHash = "e0e0e0e0"
	status, _, err := doRequest(http.MethodPut, cacheURL(srv, emptyHash), http.NoBody, 0)
	if err != nil {
		t.Fatalf("empty PUT: %v", err)
	}
	expectStatus(t, "PUT with empty body", status, http.StatusBadRequest)
	expectMissing(t, srv, emptyHash)

	if after := listDir(t, dir); !slices.Equal(after, dirBefore) {
		t.Errorf("cache directory changed: before %q, after %q", dirBefore, after)
	}
	if after := listDir(t, parent); !slices.Equal(after, parentBefore) {
		t.Errorf("parent of the cache directory changed: before %q, after %q", parentBefore, after)
	}
}

// E7: requests without a valid token get 401; /ready needs no token.
func TestE07_Authentication(t *testing.T) {
	srv := startServer(t, serverOpts{})
	url := cacheURL(srv, "a7a7a7a7")

	cases := []struct {
		name   string
		header string
	}{
		{"no Authorization header", ""},
		{"wrong token", "Bearer wrong"},
	}
	for _, c := range cases {
		for _, method := range []string{http.MethodPut, http.MethodGet} {
			var body io.Reader
			if method == http.MethodPut {
				body = strings.NewReader("data")
			}
			req, err := http.NewRequest(method, url, body)
			if err != nil {
				t.Fatal(err)
			}
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				t.Fatalf("%s %s: %v", method, c.name, err)
			}
			resp.Body.Close()
			expectStatus(t, method+" with "+c.name, resp.StatusCode, http.StatusUnauthorized)
		}
	}

	resp, err := httpClient.Get(srv.url + "/ready")
	if err != nil {
		t.Fatalf("GET /ready: %v", err)
	}
	resp.Body.Close()
	expectStatus(t, "GET /ready without token", resp.StatusCode, http.StatusOK)

	// The unauthorized PUT stored nothing.
	expectMissing(t, srv, "a7a7a7a7")
}

// E8: SIGTERM exits with code 0, and the artifact is still there after a
// restart.
func TestE08_GracefulExitAndPersistence(t *testing.T) {
	srv := startServer(t, serverOpts{})
	data := filled(16*mib, 0x5a)
	status, _ := put(t, srv, "1a2b3c4d", data)
	expectStatus(t, "PUT 1a2b3c4d", status, http.StatusOK)

	code, err := srv.stop(syscall.SIGTERM)
	if err != nil {
		t.Fatalf("stop(SIGTERM): %v", err)
	}
	if code != 0 {
		t.Errorf("exit code after SIGTERM = %d, want 0", code)
	}

	srv.restart(t)
	expectArtifact(t, srv, "1a2b3c4d", data)
}

// E9: an artifact acknowledged with 200 survives SIGKILL.
func TestE09_AbruptExitAfterUpload(t *testing.T) {
	srv := startServer(t, serverOpts{})
	marker := []byte("e2e marker: uploaded before SIGKILL")
	status, _ := put(t, srv, "deadbeef", marker)
	expectStatus(t, "PUT deadbeef", status, http.StatusOK)

	if _, err := srv.stop(syscall.SIGKILL); err != nil {
		t.Fatalf("stop(SIGKILL): %v", err)
	}
	srv.restart(t)
	expectArtifact(t, srv, "deadbeef", marker)
}

// E10: SIGKILL during an upload leaves no temporary files and no stuck
// reservation.
func TestE10_AbruptExitDuringUpload(t *testing.T) {
	dir := t.TempDir()
	srv := startServer(t, serverOpts{dir: dir})
	const hash = "abad1dea"

	pr, pw := io.Pipe()
	reqDone := make(chan error, 1)
	go func() {
		_, _, err := doRequest(http.MethodPut, cacheURL(srv, hash), pr, 8*mib)
		reqDone <- err
	}()
	if _, err := pw.Write(filled(4*mib, 0xab)); err != nil {
		t.Fatalf("writing the first 4 MiB: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	if _, err := srv.stop(syscall.SIGKILL); err != nil {
		t.Fatalf("stop(SIGKILL): %v", err)
	}
	pw.CloseWithError(errors.New("server killed"))
	select {
	case err := <-reqDone:
		if err == nil {
			t.Errorf("the interrupted PUT succeeded, want an error")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the interrupted PUT did not return within 30 s")
	}

	srv.restart(t)
	expectNoUploadTempFiles(t, dir)
	expectMissing(t, srv, hash)

	data := filled(8*mib, 0xac)
	status, _ := put(t, srv, hash, data)
	expectStatus(t, "PUT after restart", status, http.StatusOK)
	expectArtifact(t, srv, hash, data)
}

// E11: artifacts older than PORTABLE_NX_CACHE_MAX_AGE_DAYS are deleted at
// startup.
func TestE11_AgeEvictionAtStartup(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := []string{"0a0a0a01", "0a0a0a02", "0a0a0a03"}
	recent := []string{"0b0b0b01", "0b0b0b02"}
	data := map[string][]byte{}
	for i, h := range old {
		data[h] = filled(1024, byte(0x10+i))
		writeArtifact(t, dir, h, data[h], now.Add(-8*24*time.Hour))
	}
	for i, h := range recent {
		data[h] = filled(1024, byte(0x20+i))
		writeArtifact(t, dir, h, data[h], now.Add(-24*time.Hour))
	}

	srv := startServer(t, serverOpts{dir: dir, env: []string{"PORTABLE_NX_CACHE_MAX_AGE_DAYS=7"}})

	for _, h := range old {
		if fileExists(t, filepath.Join(dir, h)) {
			t.Errorf("%s (8 days old) is still on disk", h)
		}
		expectMissing(t, srv, h)
	}
	for _, h := range recent {
		if !fileExists(t, filepath.Join(dir, h)) {
			t.Errorf("%s (1 day old) was deleted from disk", h)
		}
		expectArtifact(t, srv, h, data[h])
	}
	if log := srv.log(); !logHasField(log, "age_deleted", "3") {
		t.Errorf("server log has no eviction line with age_deleted=3")
	}
}

// E12: the disk size cap is enforced at startup and after an upload, and an
// evicted artifact is not served from memory.
func TestE12_SizeCap(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	hashes := []string{"0c0c0c01", "0c0c0c02", "0c0c0c03", "0c0c0c04", "0c0c0c05"} // oldest first
	data := map[string][]byte{}
	for i, h := range hashes {
		data[h] = filled(mib, byte(0x30+i))
		writeArtifact(t, dir, h, data[h], now.Add(-time.Duration(5-i)*time.Minute))
	}

	srv := startServer(t, serverOpts{dir: dir, env: []string{
		"PORTABLE_NX_CACHE_MAX_DISK_SIZE=3MB",
		"PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE=1MB",
	}})

	for _, h := range hashes[:2] {
		if fileExists(t, filepath.Join(dir, h)) {
			t.Errorf("%s (one of the two oldest) is still on disk", h)
		}
		expectMissing(t, srv, h)
	}
	for _, h := range hashes[2:] {
		if !fileExists(t, filepath.Join(dir, h)) {
			t.Errorf("%s was deleted from disk, want it kept", h)
		}
	}
	if log := srv.log(); !logHasField(log, "size_deleted", "2") {
		t.Errorf("server log has no eviction line with size_deleted=2")
	}

	// Load the oldest remaining artifact into memory.
	oldest := hashes[2]
	expectArtifact(t, srv, oldest, data[oldest])

	// A new upload pushes the total over the cap and evicts it.
	const newHash = "0d0d0d01"
	status, _ := put(t, srv, newHash, filled(mib, 0x40))
	expectStatus(t, "PUT "+newHash, status, http.StatusOK)
	expectMissing(t, srv, oldest)
	if fileExists(t, filepath.Join(dir, oldest)) {
		t.Errorf("%s is still on disk after the upload over the cap", oldest)
	}
	expectArtifact(t, srv, newHash, filled(mib, 0x40))

	if total := artifactBytes(t, dir); total > 3*mib {
		t.Errorf("artifact files on disk total %d bytes, want <= %d", total, 3*mib)
	}
}

// E13: a parallel Nx run on a generated 20-project workspace, first without
// and then entirely from the remote cache.
func TestE13_NxParallelGeneratedWorkspace(t *testing.T) {
	requireNx(t)
	ws := createGeneratedWorkspace(t, 20)
	srv := startServer(t, serverOpts{})

	runNx(t, srv, ws, "reset")
	out1 := runNx(t, srv, ws, "run-many", "--target=build", "--parallel=3")
	t.Logf("first run:\n%s", out1)
	if !strings.Contains(out1, "Successfully ran target build for 20 projects") {
		t.Errorf("first run output lacks %q", "Successfully ran target build for 20 projects")
	}
	if strings.Contains(out1, nxCacheReadMsg) {
		t.Errorf("first run read from the cache, want no cache hits")
	}

	runNx(t, srv, ws, "reset")
	out2 := runNx(t, srv, ws, "run-many", "--target=build", "--parallel=3")
	t.Logf("second run:\n%s", out2)
	want := nxCacheReadMsg + " instead of running the command for 20 out of 20 tasks"
	if !strings.Contains(out2, want) {
		t.Errorf("second run output lacks %q", want)
	}
	if got := strings.Count(out2, nxRemoteTag); got != 20 {
		t.Errorf("second run has %d tasks marked %q, want 20", got, nxRemoteTag)
	}
}

// createGeneratedWorkspace writes an Nx workspace with n projects libs/p0 ...
// into a temporary directory and links its node_modules to the fixture's.
func createGeneratedWorkspace(t *testing.T, n int) string {
	t.Helper()
	ws := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("package.json", `{"name": "generated", "private": true}`+"\n")
	write("nx.json", `{
  "neverConnectToCloud": true,
  "targetDefaults": {
    "build": { "cache": true, "dependsOn": ["^build"], "outputs": ["{projectRoot}/dist"] }
  }
}
`)
	// Keep build outputs and Nx's own data out of the task inputs, so the
	// second run computes the same hashes as the first.
	write(".gitignore", "node_modules\ndist\n.nx\n")

	for i := range n {
		root := fmt.Sprintf("libs/p%d", i)
		delay := 200 + (i*337)%1300
		write(root+"/build.js", fmt.Sprintf(`const fs = require('fs');
const path = require('path');
setTimeout(() => {
  const dist = path.join(__dirname, 'dist');
  fs.mkdirSync(dist, { recursive: true });
  fs.writeFileSync(path.join(dist, 'out.js'), ('// p%d\n' + 'x'.repeat(5000)).slice(0, 5000));
}, %d);
`, i, delay))

		deps := "[]"
		if i%3 == 0 && i >= 2 {
			deps = fmt.Sprintf(`["p%d", "p%d"]`, i-1, i-2)
		}
		write(root+"/project.json", fmt.Sprintf(`{
  "name": "p%d",
  "root": "%s",
  "implicitDependencies": %s,
  "targets": {
    "build": {
      "executor": "nx:run-commands",
      "options": { "cwd": "%s", "command": "node build.js" }
    }
  }
}
`, i, root, deps, root))
	}

	if err := os.Symlink(filepath.Join(fixtureDir, "node_modules"), filepath.Join(ws, "node_modules")); err != nil {
		t.Fatalf("linking node_modules: %v", err)
	}
	return ws
}
