package delivery

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

type sent struct {
	channel alertrecord.Channel
	ordinal int
}

// folder is a create-once task folder that survives a runner.
type folder struct {
	mu       sync.Mutex
	sessions []alertrecord.Session
	claims   map[sent]bool
	results  map[sent]alertrecord.State
}

func newFolder() *folder {
	return &folder{claims: map[sent]bool{}, results: map[sent]alertrecord.State{}}
}

func (f *folder) BeginAlerts(_ context.Context, session alertrecord.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sessions) != 0 {
		return alertrecord.ErrClaimed
	}
	f.sessions = append(f.sessions, session)
	return nil
}

func (f *folder) ClaimAlert(_ context.Context, question alertrecord.Question, channel alertrecord.Channel, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := sent{channel, question.Ordinal}
	if f.claims[key] {
		return alertrecord.ErrClaimed
	}
	f.claims[key] = true
	return nil
}

func (f *folder) FinishAlert(ctx context.Context, question alertrecord.Question, channel alertrecord.Channel, state alertrecord.State, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results[sent{channel, question.Ordinal}] = state
	return ctx.Err()
}

type harness struct {
	*Courier
	folder  *folder
	mu      sync.Mutex
	sends   []sent
	reports []error
}

func (h *harness) sentCount(channel alertrecord.Channel) (count int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, one := range h.sends {
		if one.channel == channel {
			count++
		}
	}
	return count
}

type send func(context.Context) (alertrecord.State, error)

func accept(context.Context) (alertrecord.State, error) { return alertrecord.Accepted, nil }

// hang ends only with its context, as a stuck program does.
func hang(ctx context.Context) (alertrecord.State, error) {
	<-ctx.Done()
	return alertrecord.Uncertain, nil
}

func newHarness(saved *folder, choice setting.Setting, settingErr error, desktop, command send) *harness {
	h := &harness{folder: saved}
	record := func(channel alertrecord.Channel, run send) func(context.Context) (alertrecord.State, error) {
		return func(ctx context.Context) (alertrecord.State, error) {
			h.mu.Lock()
			h.sends = append(h.sends, sent{channel: channel})
			h.mu.Unlock()
			return run(ctx)
		}
	}
	h.Courier = New(Options{
		TaskID: strings.Repeat("a", 32), Provider: "codex:exec", Records: saved,
		Setting: func(context.Context) (setting.Setting, error) { return choice, settingErr },
		Desktop: func(ctx context.Context, _ notice.Notice) (alertrecord.State, error) {
			return record(alertrecord.Desktop, desktop)(ctx)
		},
		Command: func(ctx context.Context, _ setting.Command, _ notice.Notice) (alertrecord.State, error) {
			return record(alertrecord.Command, command)(ctx)
		},
		Report: func(err error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.reports = append(h.reports, err)
		},
	})
	return h
}

func both() setting.Setting {
	return setting.Setting{Desktop: true, Command: &setting.Command{Executable: "/notify", Timeout: time.Second}}
}

func request(id string, questions int) taskinteraction.InteractionRequest {
	return taskinteraction.InteractionRequest{ID: strings.Repeat(id, 32), Questions: make([]taskinteraction.InteractionQuestion, questions)}
}

func TestEachQuestionIsSentOncePerChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(newFolder(), both(), nil, accept, accept)
		h.Begin()
		h.Begin()
		h.Asked(request("b", 2), time.Time{})
		synctest.Wait()
		h.Asked(request("c", 1), time.Time{})
		synctest.Wait()
		h.Stop()
		if h.sentCount(alertrecord.Desktop) != 3 || h.sentCount(alertrecord.Command) != 3 || len(h.folder.results) != 6 || len(h.reports) != 0 {
			t.Fatalf("sends %v, results %v, reports %v; want three questions on each channel", h.sends, h.folder.results, h.reports)
		}
	})
}

func TestAnotherRunnerSendsNothingAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		saved := newFolder()
		saved.sessions = []alertrecord.Session{{Desktop: true}}
		h := newHarness(saved, both(), nil, accept, accept)
		h.Begin()
		h.Asked(request("b", 1), time.Time{})
		synctest.Wait()
		h.Stop()
		if len(h.sends) != 0 || len(h.reports) != 1 {
			t.Fatalf("sends %v with reports %v after a restart", h.sends, h.reports)
		}
	})
}

func TestAnExistingClaimIsNeverSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		saved := newFolder()
		saved.claims[sent{alertrecord.Desktop, 1}] = true
		h := newHarness(saved, setting.Default(), nil, accept, accept)
		h.Begin()
		h.Asked(request("b", 2), time.Time{})
		synctest.Wait()
		h.Stop()
		if h.sentCount(alertrecord.Desktop) != 1 || len(saved.results) != 1 || saved.results[sent{alertrecord.Desktop, 2}] != alertrecord.Accepted {
			t.Fatalf("sends %v, results %v; want only the unclaimed second question", h.sends, saved.results)
		}
	})
}

func TestAlertsOffSendsNothingAndSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(newFolder(), setting.Setting{}, nil, accept, accept)
		h.Begin()
		h.Asked(request("b", 1), time.Time{})
		synctest.Wait()
		h.Stop()
		if len(h.sends) != 0 || len(h.folder.claims) != 0 || len(h.folder.sessions) != 1 || h.folder.sessions[0] != (alertrecord.Session{}) {
			t.Fatalf("sends %v, claims %v, sessions %+v", h.sends, h.folder.claims, h.folder.sessions)
		}
	})
}

func TestUnreadableSettingSendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(newFolder(), setting.Setting{}, errors.New("damaged"), accept, accept)
		h.Begin()
		h.Asked(request("b", 1), time.Time{})
		synctest.Wait()
		h.Stop()
		if len(h.sends) != 0 || len(h.reports) != 1 || !h.folder.sessions[0].SettingUnreadable {
			t.Fatalf("sends %v, reports %v, sessions %+v", h.sends, h.reports, h.folder.sessions)
		}
	})
}

func TestHangingCommandDelaysNeitherTheDesktopNorTheTask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(newFolder(), both(), nil, accept, hang)
		h.Begin()
		h.Asked(request("b", 1), time.Time{})
		h.Asked(request("c", 1), time.Time{})
		synctest.Wait()
		if h.sentCount(alertrecord.Desktop) != 2 || h.sentCount(alertrecord.Command) != 1 {
			t.Fatalf("sends = %v; want both desktop alerts beside one stuck command", h.sends)
		}
		started := time.Now()
		h.Stop()
		if waited := time.Since(started); waited != 0 {
			t.Fatalf("the task waited %s for a stuck command", waited)
		}
		// The attempt that ran keeps its result; the next one was never tried.
		if h.folder.results[sent{alertrecord.Command, 1}] != alertrecord.Uncertain || h.folder.claims[sent{alertrecord.Command, 2}] {
			t.Fatalf("claims %v, results %v", h.folder.claims, h.folder.results)
		}
	})
}

func TestFailedSendIsRecordedReportedAndDoesNotStopTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fail := func(context.Context) (alertrecord.State, error) {
			return alertrecord.Failed, errors.New("broken")
		}
		h := newHarness(newFolder(), setting.Default(), nil, fail, accept)
		h.Begin()
		h.Asked(request("b", 2), time.Time{})
		synctest.Wait()
		h.Stop()
		if len(h.reports) != 2 || h.folder.results[sent{alertrecord.Desktop, 1}] != alertrecord.Failed || h.folder.results[sent{alertrecord.Desktop, 2}] != alertrecord.Failed {
			t.Fatalf("results %v, reports %v", h.folder.results, h.reports)
		}
	})
}

func TestStopWithoutBeginAndUseAfterStopAreSafe(t *testing.T) {
	h := newHarness(newFolder(), both(), nil, accept, accept)
	h.Stop()
	h.Stop()
	h.Begin()
	h.Asked(request("b", 1), time.Time{})
	if len(h.folder.sessions) != 0 || len(h.sends) != 0 {
		t.Fatalf("a stopped courier worked: sessions %v, sends %v", h.folder.sessions, h.sends)
	}
}
