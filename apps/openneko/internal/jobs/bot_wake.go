package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const (
	KindBotWake       = "bot_wake"
	BotWakeAttempts   = 3
	BotWakeRetryDelay = 30 * time.Second
	BotWakeBusyDelay  = 20 * time.Second
)

// ErrBotBusy is the answer of a wake whose bot has a turn in progress. The
// job runs again after BotWakeBusyDelay and uses no attempt.
var ErrBotBusy = errors.New("the bot has a turn in progress")

// BotWakeArgs wakes one bot for one cause: an observation, a fire of one of
// its routines, a check of one of its goals, the end of a workflow run that wrote no output, or a
// message of a group chat that names it.
type BotWakeArgs struct {
	OrgID         string `json:"orgId"`
	BotID         string `json:"botId"`
	ObservationID string `json:"observationId,omitempty"`
	RoutineID     string `json:"routineId,omitempty"`
	GoalID        string `json:"goalId,omitempty"`
	FireAt        string `json:"fireAt,omitempty"`
	WorkflowRunID string `json:"workflowRunId,omitempty"`
	// GroupThreadID and MessageID name the message of a group chat that
	// names the bot.
	GroupThreadID string `json:"groupThreadId,omitempty"`
	MessageID     string `json:"messageId,omitempty"`
	// InboxID names a note that a part of the app left in the inbox.
	InboxID string `json:"inboxId,omitempty"`
	// Setup starts the setup talk of a new install.
	Setup bool `json:"setup,omitempty"`
}

func (BotWakeArgs) Kind() string { return KindBotWake }

func (BotWakeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: BotWakeAttempts, Queue: QueueWorkRun}
}

type botWake struct {
	river.WorkerDefaults[BotWakeArgs]
	run func(ctx context.Context, args BotWakeArgs) error
}

func (w *botWake) Work(ctx context.Context, job *river.Job[BotWakeArgs]) error {
	if w.run == nil {
		return errors.New("the bot wake has no runner")
	}
	a := job.Args
	if a.OrgID == "" || a.BotID == "" || (a.ObservationID == "" && a.RoutineID == "" && a.GoalID == "" && a.WorkflowRunID == "" && a.MessageID == "" && a.InboxID == "" && !a.Setup) {
		return river.JobCancel(errors.New("the job names no org, bot or cause"))
	}
	err := w.run(ctx, a)
	if errors.Is(err, ErrBotBusy) {
		return river.JobSnooze(BotWakeBusyDelay)
	}
	return err
}

// Timeout is off: the bot turn has its own time limit.
func (w *botWake) Timeout(*river.Job[BotWakeArgs]) time.Duration { return -1 }

func (w *botWake) NextRetry(*river.Job[BotWakeArgs]) time.Time {
	return time.Now().Add(BotWakeRetryDelay)
}

// BotWake queues one wake in the caller's transaction.
func (i *Inserter) BotWake(ctx context.Context, tx pgx.Tx, args BotWakeArgs) error {
	_, err := i.client.InsertTx(ctx, tx, args, nil)
	return err
}
