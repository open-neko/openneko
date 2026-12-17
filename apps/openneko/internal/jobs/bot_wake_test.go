package jobs

import (
	"context"
	"testing"

	"github.com/riverqueue/river"
)

func TestBotWakeTakesEachCause(t *testing.T) {
	causes := map[string]BotWakeArgs{
		"observation": {ObservationID: "o"},
		"routine":     {RoutineID: "r"},
		"goal":        {GoalID: "g"},
		"run":         {WorkflowRunID: "w"},
		"message":     {MessageID: "m"},
	}
	for name, args := range causes {
		args.OrgID, args.BotID = "org", "bot"
		ran := false
		w := &botWake{run: func(context.Context, BotWakeArgs) error { ran = true; return nil }}
		if err := w.Work(context.Background(), &river.Job[BotWakeArgs]{Args: args}); err != nil || !ran {
			t.Errorf("%s: ran %v, err %v", name, ran, err)
		}
	}
	w := &botWake{run: func(context.Context, BotWakeArgs) error { return nil }}
	if err := w.Work(context.Background(), &river.Job[BotWakeArgs]{Args: BotWakeArgs{OrgID: "org", BotID: "bot"}}); err == nil {
		t.Error("a job with no cause ran")
	}
}
