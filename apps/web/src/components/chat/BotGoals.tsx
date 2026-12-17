"use client";

import { Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { MenuItem, OverflowMenu } from "@/components/ui/overflow-menu";
import { RowList } from "@/components/ui/row-list";
import { Switch } from "@/components/ui/switch";
import { Segment, SegmentedControl } from "@/components/ui/tabs";
import { goalChange, goalPauseLabel, splitGoal, type BotGoal } from "@/lib/bots";

const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

function Timing({ goal }: { goal: BotGoal }) {
  const paused = goalPauseLabel(goal);
  if (paused) return <>{paused}</>;
  if (!goal.nextAt) return <>{goal.rhythm}</>;
  return (
    <>
      {goal.rhythm ? `${goal.rhythm} · ` : ""}Next check <LocalDateTime value={goal.nextAt} relativeDay />
    </>
  );
}

/** The goals of a bot: its state, its newest check, and what the bot may do with no question. */
export function BotGoals({
  goals,
  busy,
  plain = false,
  onChange,
  onRemove,
}: {
  goals: BotGoal[];
  busy: string | null;
  /** Rows with a line between them, for a page that is a list. The default is one card. */
  plain?: boolean;
  onChange: (id: string, change: { enabled?: boolean; level?: 2 | 3 }) => void;
  onRemove?: (goal: BotGoal) => void;
}) {
  return (
    <RowList framed={!plain}>
      {goals.map((goal) => {
        const { title, rest } = splitGoal(goal.text);
        const active = goal.state === "active";
        const note = goal.progress[0];
        const change = goalChange(goal.progress);
        return (
          <li key={goal.id} className={plain ? "goal py-4" : "goal p-4"}>
            <div className="goal-head">
              <Badge variant={active ? "success" : goal.pausedReason === "no_progress" ? "watch" : "muted"}>
                {active ? "Active" : "Paused"}
              </Badge>
              <span className="goal-controls">
                <Switch
                  checked={active}
                  disabled={busy === goal.id}
                  aria-label={`Work on the goal: ${title}`}
                  onCheckedChange={(on) => onChange(goal.id, { enabled: on })}
                />
                {onRemove ? (
                  <OverflowMenu label={`More actions for the goal: ${title}`}>
                    <MenuItem danger onSelect={() => onRemove(goal)}>
                      <Trash2 aria-hidden="true" strokeWidth={1.9} />
                      Remove goal
                    </MenuItem>
                  </OverflowMenu>
                ) : null}
              </span>
            </div>
            <div className="goal-what">
              <p className="goal-title">{title}</p>
              {rest ? <p className="goal-body">{rest}</p> : null}
              <p className="goal-meta">
                <Timing goal={goal} />
              </p>
            </div>
            <div className="goal-latest">
              <p className="goal-label">
                {note ? (
                  <>
                    Latest check · <LocalDateTime value={note.at} relativeDay />
                  </>
                ) : (
                  "Latest check"
                )}
              </p>
              {note?.value != null ? (
                <p className="goal-measure">
                  {number.format(note.value)}
                  {change !== null ? (
                    <span className="goal-change">
                      {change > 0 ? "+" : ""}
                      {change.toFixed(1)}% since the check before
                    </span>
                  ) : null}
                </p>
              ) : null}
              <p className="goal-note">{note ? note.text : "I have not checked this goal yet."}</p>
            </div>
            <div className="goal-authority">
              <p className="goal-label">Before I act</p>
              <SegmentedControl aria-label={`Before I act on the goal: ${title}`}>
                <Segment selected={goal.level === 2} disabled={busy === goal.id} onClick={() => onChange(goal.id, { level: 2 })}>
                  Ask me first
                </Segment>
                <Segment selected={goal.level === 3} disabled={busy === goal.id} onClick={() => onChange(goal.id, { level: 3 })}>
                  Go ahead
                </Segment>
              </SegmentedControl>
              <p className="goal-meta">
                {goal.level === 3
                  ? "I do what you allowed before, and I ask you about each other step."
                  : "I propose each step and wait for your yes."}
              </p>
            </div>
          </li>
        );
      })}
    </RowList>
  );
}
