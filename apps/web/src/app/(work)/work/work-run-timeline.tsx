"use client";

import { Loader2 } from "lucide-react";
import ReactMarkdown from "@/lib/safe-markdown";
import { Fragment, useMemo } from "react";
import {
  WORKSPACE_MARKDOWN_COMPONENTS as MARKDOWN_COMPONENTS,
  linkifyWorkspacePaths,
} from "@/lib/linkify-workspace-paths";
import {
  ActionRequestCard,
  RuleSavedCard,
  WorkflowSavedCard,
  extractActionRequestEvents,
  extractRuleSaveEvent,
  extractWorkflowSaveEvent,
  stripNekoFences,
} from "@/components/RuleChatBubble";
import { SecretRequest } from "@/components/chat/SecretRequest";
import { SourceRequest } from "@/components/chat/SourceRequest";
import { AuthorityRequest } from "@/components/chat/AuthorityRequest";
import { presentWorkFailure } from "@/lib/work-failure";
import { useWorkShell } from "../work-shell-context";
import { ActionApprovalRow } from "./work-action-approval";
import { AnswerRunFooter } from "./work-answer-footer";
import { fallbackAnswerSurface, surfaceComponents } from "./work-answer-surface";
import { REMARK_PLUGINS } from "./work-markdown";
import {
  AnswerInProgress,
  CapabilityDeniedNotice,
  NeedsInputNotice,
  StreamingBlockPlaceholder,
  WorkFailureNotice,
} from "./work-notices";
import { holdOpenBlock } from "./work-streaming-text";
import { ProviderProgress, WorkTrail, liveStep, useElapsed } from "./work-progress";
import { botLiveLine } from "./work-bot-status";
import { SurfaceBlock } from "./work-surface";
import { TRAIL_KINDS, buildRunTimeline, liveFoldIndexes } from "./work-timeline-model";
import { ToolGroup } from "./work-tool-rows";
import type { RunRecord, TimelineItem, WorkEvent } from "./work-types";
import { BotMessageFoot, type BotMessageActions } from "./work-message-actions";

function FenceAwareBubble({
  keyPrefix,
  raw,
  actions,
}: {
  keyPrefix: string;
  raw: string;
  actions?: BotMessageActions;
}) {
  const text = stripNekoFences(raw);
  const ruleEvent = extractRuleSaveEvent(raw);
  const workflowEvent = extractWorkflowSaveEvent(raw);
  const actionEvents = extractActionRequestEvents(raw);
  return (
    <>
      {text ? (
        <div key={`${keyPrefix}-text`} className={`work-bubble-row${actions ? " is-bot-message" : ""}`}>
          <div className="work-bubble">
            <div className="work-markdown">
              <ReactMarkdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>{linkifyWorkspacePaths(text)}</ReactMarkdown>
            </div>
          </div>
          {actions ? <BotMessageFoot actions={actions} /> : null}
        </div>
      ) : null}
      {ruleEvent ? (
        <div key={`${keyPrefix}-rule`} className="flex justify-start mt-1.5 text-left">
          <RuleSavedCard payload={ruleEvent} href="/admin/rules" />
        </div>
      ) : null}
      {workflowEvent ? (
        <div key={`${keyPrefix}-workflow`} className="flex justify-start mt-1.5 text-left">
          <WorkflowSavedCard payload={workflowEvent} href="/workflows" />
        </div>
      ) : null}
      {actionEvents.map((a, i) => (
        <div key={`${keyPrefix}-action-${i}`} className="flex justify-start mt-1.5 text-left">
          <ActionRequestCard payload={a} href="/actions?filter=awaiting" />
        </div>
      ))}
    </>
  );
}

export function RunTimeline({
  threadId,
  run,
  events,
  pending,
  fallbackContent,
  reasoningExpanded,
  showTools = true,
  avatar,
  actions,
}: {
  threadId: string;
  run: RunRecord | null;
  events: WorkEvent[];
  pending: boolean;
  fallbackContent: string;
  /** Show every reasoning note and tool call in full, in every run. */
  reasoningExpanded: boolean;
  /** A bot chat hides tool calls; an approval still shows. */
  showTools?: boolean;
  /** The bot's neko at the head of the turn, in place of the route dot. */
  avatar?: React.ReactNode;
  /** Reply and React on a finished bot answer. */
  actions?: BotMessageActions;
}) {
  const { insertComposerRef, submitFollowUp } = useWorkShell();
  const presentation = useMemo(
    () => buildRunTimeline(events, run?.id ?? "pending"),
    [events, run?.id],
  );
  const hasSurface = presentation.items.some((item) => item.kind === "surface");
  const hasChoice = presentation.items.some((item) =>
    item.kind === "surface" && [...surfaceComponents(item.messages).values()].some((component) => component.component === "Choice"),
  );
  const hasText = presentation.items.some((item) => item.kind === "text");
  const hasError = presentation.items.some((item) => item.kind === "error");
  const fallbackFailure = presentWorkFailure(fallbackContent);
  const fallbackIsTechnicalFailure =
    !pending && !hasText && !run?.error && fallbackFailure.technical;
  const persistedText =
    !pending &&
    !hasText &&
    !fallbackIsTechnicalFailure &&
    fallbackContent.trim()
      ? fallbackContent
      : "";
  const persistedVitals = useMemo(
    () =>
      !pending && !hasSurface
        ? fallbackAnswerSurface(
            run?.id ?? "persisted",
            "",
            presentation.vitals,
            presentation.sources,
            presentation.items.some((item) => item.kind === "capability"),
          )
        : [],
    [
      hasSurface,
      pending,
      presentation.items,
      presentation.sources,
      presentation.vitals,
      run?.id,
    ],
  );
  const hasContent =
    presentation.items.length > 0 ||
    Boolean(persistedText) ||
    persistedVitals.length > 0;

  const kinds = presentation.items.map((item) => item.kind);
  const answerActions = pending ? undefined : actions;
  const lastText = kinds.lastIndexOf("text");
  const lastProgress = kinds.lastIndexOf("progress");
  const lastTools = kinds.lastIndexOf("tools");
  const elapsed = useElapsed(run?.createdAt, pending);
  // The controls of a bot message sit under its last text. An answer that
  // ends in a card with no text gets them under the card.
  const lastTextItem = lastText === -1 ? null : presentation.items[lastText];
  const lastTextShown =
    lastTextItem?.kind === "text" && !presentWorkFailure(lastTextItem.content).technical
      ? stripNekoFences(lastTextItem.content)
      : "";
  const endsInCard = kinds.some((kind) => kind === "surface" || kind === "secret_request" || kind === "source_request" || kind === "authority_request");
  const footOnText = !endsInCard && Boolean(lastTextShown || (persistedText && stripNekoFences(persistedText)));
  const renderItem = (item: TimelineItem, index: number) => {
    if (item.kind === "text") {
      const failure = presentWorkFailure(item.content);
      if (failure.technical) {
        return (
          <WorkFailureNotice
            key={`text-error-${index}`}
            message={item.content}
          />
        );
      }
      if (pending && index > lastTools) {
        const { shown, held } = holdOpenBlock(item.content);
        return (
          <Fragment key={`text-${index}`}>
            <FenceAwareBubble keyPrefix={`text-${index}`} raw={shown} />
            {held ? <StreamingBlockPlaceholder block={held} /> : null}
          </Fragment>
        );
      }
      return (
        <FenceAwareBubble
          key={`text-${index}`}
          keyPrefix={`text-${index}`}
          raw={item.content}
          actions={index === lastText && footOnText ? answerActions : undefined}
        />
      );
    }
    if (item.kind === "card_pending") {
      return pending ? <StreamingBlockPlaceholder key={`card-pending-${index}`} block="card" /> : null;
    }
    if (item.kind === "interim") {
      return (
        <FenceAwareBubble
          key={`interim-${item.id}-${index}`}
          keyPrefix={`interim-${item.id}-${index}`}
          raw={item.content}
        />
      );
    }
    if (item.kind === "progress") {
      // The status row shows the newest note of a run at work as one line.
      if (pending && !reasoningExpanded && index === lastProgress) return null;
      return (
        <ProviderProgress
          key={`progress-${item.id}-${index}`}
          content={item.content}
          live={pending && index === lastProgress}
          collapsed={!reasoningExpanded && index !== lastProgress}
        />
      );
    }
    if (item.kind === "tools") {
      // Approvals render on their own below, never inside a collapsible group.
      const tools = item.tools.filter((tool) => !tool.approval);
      if (tools.length === 0 || !showTools) return null;
      return (
        <ToolGroup
          key={`tools-${index}`}
          tools={tools}
          threadId={threadId}
          runId={run?.id ?? ""}
        />
      );
    }
    if (item.kind === "surface") {
      return <SurfaceBlock key={`surface-${index}`} messages={item.messages} />;
    }
    if (item.kind === "capability") {
      return (
        <CapabilityDeniedNotice
          key={`capability-${item.denial.host}-${index}`}
          denial={item.denial}
          canAdminister={run?.actorRole === "admin"}
        />
      );
    }
    if (item.kind === "needs_input") {
      return (
        <NeedsInputNotice
          key={`needs-input-${index}`}
          request={item.request}
          onRespond={(text) => insertComposerRef.current?.(text)}
        />
      );
    }
    if (item.kind === "secret_request") {
      return (
        <SecretRequest
          key={`secret-${item.request.site}-${index}`}
          request={item.request}
          onSaved={(text) => submitFollowUp(text)}
        />
      );
    }
    if (item.kind === "source_request") {
      return (
        <SourceRequest
          key={`source-${index}`}
          request={item.request}
          threadId={threadId}
        />
      );
    }
    if (item.kind === "authority_request") {
      return (
        <AuthorityRequest
          key={`authority-${item.request.id}`}
          request={item.request}
          onAnswered={(text) => submitFollowUp(text)}
        />
      );
    }
    if (item.kind === "notice") {
      return <p key={`notice-${index}`} className="work-run-stopped" role="status">{item.message}</p>;
    }
    if (item.kind === "stopped") {
      return <p key={`stopped-${index}`} className="work-run-stopped">Stopped.</p>;
    }
    return <WorkFailureNotice key={`error-${index}`} message={item.message} />;
  };
  // A finished answer folds its whole working trail (reasoning, tool calls
  // and interim notes) into one row, so the answer leads.
  const trail = presentation.items
    .map((item, index) => ({ item, index }))
    .filter(({ item }) => TRAIL_KINDS.has(item.kind) && (showTools || item.kind !== "tools"));
  const answered = !pending && trail.length > 0 && (hasText || hasSurface || Boolean(persistedText));
  const dropTrail = answered && !showTools;
  const foldTrail = answered && showTools && !reasoningExpanded;
  const liveFold = !reasoningExpanded && pending ? liveFoldIndexes(presentation.items) : new Set<number>();
  const firstLiveFold = liveFold.size ? Math.min(...liveFold) : -1;

  // An approval asks the operator to act, so it never folds into the trail.
  const approvals = presentation.items.flatMap((item) =>
    item.kind === "tools" ? item.tools.filter((tool) => tool.approval) : [],
  );

  return (
    <div className={`work-timeline flex flex-col gap-2.5 mt-1${avatar ? " has-avatar" : ""}`}>
      {avatar ? <span className="work-timeline-avatar">{avatar}</span> : null}
      {foldTrail ? (
        <WorkTrail run={run} items={trail.map(({ item }) => item)}>
          {trail.map(({ item, index }) => renderItem(item, index))}
        </WorkTrail>
      ) : null}
      {approvals.map((tool) => (
        <ActionApprovalRow key={`approval-${tool.id}`} threadId={threadId} runId={run?.id ?? ""} tool={tool} />
      ))}
      {presentation.items.map((item, index) => {
        if (index === firstLiveFold) {
          const folded = [...liveFold]
            .map((i) => ({ item: presentation.items[i], index: i }))
            .filter(({ item }) => showTools || item.kind !== "tools");
          if (folded.length === 0 || !showTools) return null;
          return (
            <WorkTrail key="live-trail" run={null} items={folded.map((f) => f.item)} title="Earlier steps" className="work-trail work-live-trail">
              {folded.map((f) => renderItem(f.item, f.index))}
            </WorkTrail>
          );
        }
        if (liveFold.has(index)) return null;
        if (!pending && (item.kind === "surface" || item.kind === "secret_request" || item.kind === "source_request" || item.kind === "authority_request")) return null;
        return (foldTrail || dropTrail || (pending && !showTools)) && TRAIL_KINDS.has(item.kind) ? null : renderItem(item, index);
      })}

      {fallbackIsTechnicalFailure ? (
        <WorkFailureNotice message={fallbackContent} />
      ) : null}

      {persistedText ? (
        <FenceAwareBubble
          keyPrefix="persisted-answer"
          raw={persistedText}
          actions={footOnText ? answerActions : undefined}
        />
      ) : null}

      {/* A finished answer reads text first, then its cards and forms, whatever order the events came in. */}
      {!pending
        ? presentation.items.map((item, index) =>
            item.kind === "surface" || item.kind === "secret_request" || item.kind === "source_request" || item.kind === "authority_request" ? renderItem(item, index) : null,
          )
        : null}

      {answerActions && hasContent && !footOnText ? (
        <div className="work-bubble-row is-bot-message">
          <BotMessageFoot actions={answerActions} />
        </div>
      ) : null}

      {persistedVitals.length > 0 ? (
        <SurfaceBlock messages={persistedVitals} />
      ) : null}

      {pending && !hasSurface && showTools ? (
        <AnswerInProgress
          since={run?.createdAt}
          sources={presentation.sources}
        />
      ) : null}
      {pending && !showTools ? (
        <div className="chat-typing" role="status" aria-live="polite">
          <span className="chat-typing-dots" aria-hidden="true">
            <i />
            <i />
            <i />
          </span>
          <span className="chat-typing-line">{botLiveLine(presentation.items, presentation.lastStatus, presentation.statusIsNewest)}</span>
        </div>
      ) : null}
      {pending && showTools ? (
        <div className="work-status-row">
          <Loader2 className="work-status-spin" size={12} />
          <span>{liveStep(presentation.items, presentation.lastStatus, presentation.statusIsNewest) ?? "Working…"}</span>
          {elapsed ? <span className="work-status-elapsed">{elapsed}</span> : null}
        </div>
      ) : null}
      {!pending && run?.error && !hasError ? (
        <WorkFailureNotice message={run.error} />
      ) : null}
      {!pending && hasContent ? (
        <AnswerRunFooter
          run={run}
          sources={presentation.sources}
          artifacts={presentation.artifacts}
          followups={hasChoice || !showTools ? [] : presentation.followups}
          evidence={showTools}
          onFollowup={(prompt) => insertComposerRef.current?.(prompt)}
        />
      ) : null}
    </div>
  );
}
