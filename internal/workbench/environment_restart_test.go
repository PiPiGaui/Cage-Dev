package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func restartFixture(t *testing.T, running bool) *Server {
	t.Helper()
	s := testServer(t)
	dir := s.instanceDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lima.yaml", "diffdisk"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("existing environment"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if running {
		if err := writePrivate(filepath.Join(dir, "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
			t.Fatal(err)
		}
	}
	s.networkPaused = true
	t.Cleanup(s.jobs.close)
	return s
}

func TestRestartEnvironmentKeepsExistingDiskAndUsesStartupChecks(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprint("running=", running), func(t *testing.T) {
			s := restartFixture(t, running)
			var calls []string
			s.deviceReset.stopEnv = func() error { calls = append(calls, "stop"); return nil }
			s.deviceReset.startEnv = func(syncTimezone bool) error {
				if !syncTimezone {
					t.Error("normal start options not used")
				}
				if s.networkPaused {
					t.Error("explicit recovery did not request an upstream check")
				}
				calls = append(calls, "start")
				return networkCheckError{errors.New("exit check timed out")}
			}
			id := uuid.NewString()
			w := desktopRequestForTest(s, "POST", "/api/environment/restart", []byte(fmt.Sprintf(`{"request_id":%q}`, id)))
			if w.Code != 200 {
				t.Fatalf("start: %d %s", w.Code, w.Body.String())
			}
			job := awaitJobIdle(t, &s.jobs)
			expect := "start"
			if running {
				expect = "stop,start"
			}
			if strings.Join(calls, ",") != expect || !job.NetworkCheckFailed || job.Error == "" {
				t.Fatalf("calls=%v job=%+v", calls, job)
			}
			b, err := os.ReadFile(filepath.Join(s.instanceDir(), "diffdisk"))
			if err != nil || string(b) != "existing environment" {
				t.Fatal("disk lost")
			}
			if s.networkOpenLocked(time.Now()) {
				t.Fatal("failed check opened network")
			}
		})
	}
}

func TestEnvironmentRestartStopFailureAndLaterPause(t *testing.T) {
	for _, fail := range []bool{true, false} {
		t.Run(fmt.Sprint("stop-fails=", fail), func(t *testing.T) {
			s := restartFixture(t, true)
			var starts atomic.Int32
			s.deviceReset.stopEnv = func() error {
				if fail {
					return errors.New("unable to stop VM")
				}
				s.mu.Lock()
				s.safety.pauseVersion++
				s.networkPaused = true
				s.mu.Unlock()
				return nil
			}
			s.deviceReset.startEnv = func(bool) error { starts.Add(1); return nil }
			_, err := s.submitJobWithInitiatorTarget(jobInitiatorDesktop, environmentRestartKind, uuid.NewString(), s.restartExistingEnvironment)
			if err != nil {
				t.Fatal(err)
			}
			job := awaitJobIdle(t, &s.jobs)
			if fail && (job.Error == "" || starts.Load() != 0) {
				t.Fatalf("unexpected continuation: %+v", job)
			}
			if !fail && (job.Error != "" || starts.Load() != 1) {
				t.Fatalf("restart missing: %+v", job)
			}
			if !s.networkPaused {
				t.Fatal("overrode a pause or stop failure")
			}
		})
	}
}

func TestPairedEnvironmentRestartReceiptsAndScope(t *testing.T) {
	s := restartFixture(t, true)
	room, end := context.WithCancel(context.Background())
	defer end()
	proof := "restart-test-room"
	s.phones.slots = []*phoneSlot{{roomCtx: room, roomProof: proof, record: phoneRecord{ID: newPhoneID()}}}
	const phonePath = "/api/mobile/cli/environment/restart"
	id := uuid.NewString()
	body := fmt.Sprintf(`{"request_id":%q}`, id)
	if w := phoneRequestForTest(t, s, "POST", phonePath, body, "wrong"); w.Code != 403 {
		t.Fatalf("unpaired returned %d", w.Code)
	}
	if w := phoneRequestForTest(t, s, "POST", "/api/environment/restart", body, proof); w.Code != 403 {
		t.Fatalf("phone reached desktop route: %d", w.Code)
	}
	if w := phoneRequestForTest(t, s, "POST", phonePath, `{"request_id":"x"}`, proof); w.Code != 400 {
		t.Fatalf("bad id: %d", w.Code)
	}
	if w := phoneRequestForTest(t, s, "POST", phonePath, fmt.Sprintf(`{"request_id":%q,"reset":true}`, id), proof); w.Code != 400 {
		t.Fatalf("unknown request: %d", w.Code)
	}
	block := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var stops atomic.Int32
	s.deviceReset.stopEnv = func() error { stops.Add(1); close(block); <-release; return nil }
	s.deviceReset.startEnv = func(bool) error { return nil }
	type state struct {
		Busy bool
		Job  *environmentRestartJob
	}
	call := func(method, payload string, code int) state {
		t.Helper()
		w := phoneRequestForTest(t, s, method, phonePath, payload, proof)
		if w.Code != code {
			t.Fatalf("status %d expected %d: %s", w.Code, code, w.Body.String())
		}
		var result state
		if code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(w.Body.String(), `"log"`) || strings.Contains(w.Body.String(), `"workspace"`) {
				t.Fatal("job internals leaked")
			}
		}
		return result
	}
	if got := call(http.MethodGet, "", 200); got.Job != nil {
		t.Fatal("phantom job")
	}
	first := call(http.MethodPost, body, 200)
	select {
	case <-block:
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
	for _, v := range []state{call("POST", body, 200), call("GET", "", 200)} {
		if v.Job == nil || v.Job.ID != first.Job.ID || !v.Job.Running || !v.Busy {
			t.Fatalf("missing live receipt: %+v", v)
		}
	}
	call("POST", fmt.Sprintf(`{"request_id":%q}`, uuid.NewString()), 409)
	close(release)
	awaitJobIdle(t, &s.jobs)
	for range 2 {
		if _, err := s.submitJob("project", func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		awaitJobIdle(t, &s.jobs)
	}
	for _, v := range []state{call("POST", body, 200), call("GET", "", 200)} {
		if v.Job == nil || v.Job.ID != first.Job.ID || v.Job.Running || v.Job.Error != "" || v.Busy {
			t.Fatalf("lost original receipt: %+v", v)
		}
	}
	if stops.Load() != 1 {
		t.Fatalf("stopped %d times", stops.Load())
	}
	end()
	call("GET", "", 403)
}

func TestEnvironmentRestartRequiresExistingInstance(t *testing.T) {
	s := testServer(t)
	s.deviceReset.startEnv = func(bool) error { t.Fatal("must not install"); return nil }
	if err := s.restartExistingEnvironment(); err == nil || !strings.Contains(err.Error(), "现有环境") {
		t.Fatalf("got %v", err)
	}
}
