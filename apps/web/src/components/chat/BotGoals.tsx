"use client";

import { LocalDateTime } from "@/components/ui/local-date-time";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";
import { Switch } from "@/components/ui/switch";
import { Segment, SegmentedControl } from "@/components/ui/tabs";
import { goalPauseLabel, type BotGoal } from "@/lib/bots";

/** The goals of a bot: the switch that pauses a goal, and how much the bot may do for it with no question. */
export function BotGoals({
  goals,
  busy,
  onChange,
  onRemove,
}: {
  goals: BotGoal[];
  busy: string | null;
  onChange: (id: string, change: { enabled?: boolean; level?: 2 | 3 }) => void;
  onRemove?: (goal: BotGoal) => void;
}) {
  return (
    <ul className="chat-panel-card chat-panel-rows">
      {goals.map((goal) => {
        const paused = goalPauseLabel(goal);
        const note = goal.progress[0];
        return (
          <li key={goal.id} className="chat-goal">
            <div className="chat-goal-top">
              <span className="chat-panel-copy">
                <span className="chat-goal-text">{goal.text}</span>
                <span className="chat-panel-meta">
                  {paused ??
                    (goal.nextAt ? (
                      <>
                        {goal.rhythm ? `${goal.rhythm} · ` : ""}Next check <LocalDateTime value={goal.nextAt} relativeDay />
                      </>
                    ) : (
                      goal.rhythm || "Active"
                    ))}
                </span>
              </span>
              <Switch
                checked={goal.state === "active"}
                disabled={busy === goal.id}
                aria-label={`Work on the goal: ${goal.text}`}
                onCheckedChange={(on) => onChange(goal.id, { enabled: on })}
              />
              {onRemove ? (
                <OverflowMenu label={`More actions for the goal: ${goal.text}`}>
                  <MenuItem danger onSelect={() => onRemove(goal)}>
                    Remove
                  </MenuItem>
                </OverflowMenu>
              ) : null}
            </div>
            <SegmentedControl aria-label={`What the bot may do for the goal: ${goal.text}`}>
              <Segment selected={goal.level === 2} disabled={busy === goal.id} onClick={() => onChange(goal.id, { level: 2 })}>
                Ask me first
              </Segment>
              <Segment selected={goal.level === 3} disabled={busy === goal.id} onClick={() => onChange(goal.id, { level: 3 })}>
                Go ahead
              </Segment>
            </SegmentedControl>
            <p className="chat-goal-note">
              {goal.level === 3
                ? "The bot does what you allowed before, and asks you about each other step."
                : "The bot proposes each step and waits for your yes."}
            </p>
            {note ? (
              <p className="chat-goal-note">
                <LocalDateTime value={note.at} relativeDay /> · {note.text}
              </p>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}
