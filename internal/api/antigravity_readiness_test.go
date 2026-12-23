package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	pty "github.com/aymanbagabas/go-pty"
)

// fakeAgyPID is far above any real process ID, so procfs discovery misses it.
const fakeAgyPID = 2147483000

// signedOutAgyBody is what agy 1.5.14 answers when it has no login.
const signedOutAgyBody = `{"code":"internal","message":"internal: failed to get load code assist response: error getting token source: You are not logged into Antigravity. (error ID: f6e8)"}`

// agyQuotaServer serves the quota RPC with the given answer and reports the
// language server as present on every other route.
func agyQuotaServer(t *testing.T, status int, body string) (string, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == agyQuotaSummaryRPC {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	_, portText, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return srv.URL, port
}

// fakeAgyPort makes port discovery report one listening port for fakeAgyPID.
func fakeAgyPort(r *AntigravityCLIRunner, port int) {
	r.client.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		switch runtime.GOOS {
		case "windows":
			return []byte(fmt.Sprintf("  TCP    127.0.0.1:%d    0.0.0.0:0    LISTENING    %d\r\n", port, fakeAgyPID)), nil
		case "darwin":
			return []byte(fmt.Sprintf("agy %d user 10u IPv4 0x1 0t0 TCP 127.0.0.1:%d (LISTEN)\n", fakeAgyPID, port)), nil
		default:
			return []byte(fmt.Sprintf("LISTEN 0 128 127.0.0.1:%d 0.0.0.0:* users:((\"agy\",pid=%d,fd=10))\n", port, fakeAgyPID)), nil
		}
	}
}

func TestAgyReadinessErrorNamesTheFailedStage(t *testing.T) {
	r := NewAntigravityCLIRunner(nil)
	defer r.Stop()
	check := func(want ...string) {
		t.Helper()
		_, err := r.checkReady(context.Background(), fakeAgyPID, "csrf-secret")
		if err == nil {
			t.Fatalf("expected a readiness error containing %q", want)
		}
		for _, part := range want {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("readiness error %q does not contain %q", err, part)
			}
		}
		for _, private := range []string{"csrf-secret", "error ID", "someone@example.com"} {
			if strings.Contains(err.Error(), private) {
				t.Errorf("readiness error %q leaks %q", err, private)
			}
		}
	}

	r.client.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("synthetic discovery failure")
	}
	check("port discovery", "synthetic discovery failure")

	r.client.runCommand = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	check("port discovery", "not listening")

	notAgy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer notAgy.Close()
	_, portText, _ := net.SplitHostPort(notAgy.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	fakeAgyPort(r, port)
	check("API probe", portText)

	_, port = agyQuotaServer(t, http.StatusInternalServerError, signedOutAgyBody)
	fakeAgyPort(r, port)
	check("quota endpoint", "HTTP 500 (internal)", "not signed in")

	_, port = agyQuotaServer(t, http.StatusServiceUnavailable, `{"code":"someone@example.com","message":"someone@example.com"}`)
	fakeAgyPort(r, port)
	check("quota endpoint", "HTTP 503")
}

func TestAgyAwaitReadyReportsTheLastCheckWhenTheProcessExits(t *testing.T) {
	r := NewAntigravityCLIRunner(nil)
	defer r.Stop()
	_, port := agyQuotaServer(t, http.StatusInternalServerError, signedOutAgyBody)
	fakeAgyPort(r, port)
	exited := make(chan struct{})
	close(exited)
	sess := &agySession{cmd: &pty.Cmd{Process: &os.Process{Pid: fakeAgyPID}}, waitDone: exited}

	_, err := r.awaitReady(context.Background(), sess)
	if !errors.Is(err, ErrAgyNotReady) {
		t.Fatalf("err = %v, want ErrAgyNotReady", err)
	}
	for _, part := range []string{"exited early", "quota endpoint", "HTTP 500"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("err = %q, want it to contain %q", err, part)
		}
	}
}

// An account stuck in its readiness wait holds the launch slot for up to 90s.
// An account with a warm session must still be polled in the meantime.
func TestAgyWarmSessionIsPolledWhileAnotherAccountIsLaunching(t *testing.T) {
	url, port := agyQuotaServer(t, http.StatusOK, agyWarmQuotaJSON)
	warm := NewAntigravityCLIRunner(nil)
	defer warm.rootCancel()
	warm.sess = &agySession{
		cmd:  &pty.Cmd{Process: &os.Process{Pid: fakeAgyPID}},
		conn: &AntigravityConnection{BaseURL: url, Port: port, Protocol: "http"},
	}
	// There is no real process behind this session: make teardown a no-op.
	warm.sess.stopOnce.Do(func() {})

	agyPollSerial <- struct{}{}
	defer func() { <-agyPollSerial }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	snap, err := warm.Fetch(ctx)
	if err != nil {
		t.Fatalf("a warm account waited for another account's launch: %v", err)
	}
	if len(snap.Models) == 0 {
		t.Fatal("warm poll returned no models")
	}

	// Without a session the account does need the slot, and must give up when
	// its context ends rather than launch alongside the other account.
	cold := NewAntigravityCLIRunner(nil)
	defer cold.Stop()
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if _, err := cold.Fetch(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cold fetch err = %v, want it to wait for the launch slot", err)
	}
}

const agyWarmQuotaJSON = `{"response":{"groups":[{"displayName":"Gemini models","buckets":[{"bucketId":"gemini-5h","remainingFraction":0.5}]}]}}`
