"use client";

import { Check, Copy, Reply, SmilePlus, X } from "lucide-react";
import { useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button, IconButton } from "@/components/ui/button";
import { LocalDateTime } from "@/components/ui/local-date-time";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tooltip } from "@/components/ui/tooltip";
import { REACTIONS, nextReaction } from "./work-reply";
import type { BotReaction, MessageQuote } from "./work-types";

export type BotMessageActions = {
  reaction: string | null;
  completedAt?: string | null;
  latest?: boolean;
  onCopy?: () => void;
  onReply: () => void;
  onReact: (reaction: string | null) => void;
};

function quoteAuthor(quote: MessageQuote, assistantName: string) {
  return quote.role === "user" ? "You" : quote.author || assistantName;
}

/** The message that a message replies to, above its text. */
export function MessageQuoteBlock({
  quote,
  assistantName,
  onOpen,
}: {
  quote: MessageQuote;
  assistantName: string;
  onOpen?: (id: string) => void;
}) {
  return (
    <Button
      variant="ghost"
      className="chat-quote"
      onClick={() => onOpen?.(quote.id)}
      aria-label={`Show the message of ${quoteAuthor(quote, assistantName)}`}
    >
      <strong>{quoteAuthor(quote, assistantName)}</strong>
      <span>{quote.excerpt}</span>
    </Button>
  );
}

/** The quote of the message that the person replies to, above the composer input. */
export function ComposerQuote({
  quote,
  assistantName,
  onClose,
}: {
  quote: MessageQuote;
  assistantName: string;
  onClose: () => void;
}) {
  return (
    <div className="chat-composer-quote" role="group" aria-label="Reply to a message">
      <div className="chat-composer-quote-text">
        <strong>Reply to {quoteAuthor(quote, assistantName)}</strong>
        <span>{quote.excerpt}</span>
      </div>
      <IconButton label="Close the reply" size="icon-sm" variant="ghost" onClick={onClose}>
        <X size={14} />
      </IconButton>
    </div>
  );
}

export function CopyButton({ onCopy }: { onCopy: () => void }) {
  const [copied, setCopied] = useState(false);
  return (
    <IconButton
      label={copied ? "Copied" : "Copy"}
      size="icon-sm"
      variant="ghost"
      onClick={() => {
        onCopy();
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1200);
      }}
    >
      {copied ? <Check size={12} /> : <Copy size={12} />}
    </IconButton>
  );
}

export function ReplyButton({ onReply }: { onReply: () => void }) {
  return (
    <IconButton label="Reply" size="icon-sm" variant="ghost" onClick={onReply}>
      <Reply size={12} />
    </IconButton>
  );
}

function ReactButton({ reaction, onReact }: { reaction: string | null; onReact: (reaction: string | null) => void }) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <IconButton label="React" size="icon-sm" variant="ghost">
          <SmilePlus size={12} />
        </IconButton>
      </PopoverTrigger>
      <PopoverContent className="chat-react-bar" side="top" align="start" aria-label="Reactions">
        {REACTIONS.map(({ emoji, name }) => (
          <Button
            key={emoji}
            variant="ghost"
            size="icon"
            className="chat-react-option"
            aria-label={reaction === emoji ? `Remove reaction ${name}` : `React with ${name}`}
            aria-pressed={reaction === emoji}
            onClick={() => {
              setOpen(false);
              onReact(nextReaction(reaction, emoji));
            }}
          >
            {emoji}
          </Button>
        ))}
      </PopoverContent>
    </Popover>
  );
}

/** The reaction chip, then Reply and React, below a bot message. */
export function BotMessageFoot({ actions }: { actions: BotMessageActions }) {
  return (
    <div className={actions.latest ? "chat-message-foot is-latest" : "chat-message-foot"}>
      <div className="work-bubble-actions chat-message-bar">
        {actions.onCopy ? <CopyButton onCopy={actions.onCopy} /> : null}
        <ReplyButton onReply={actions.onReply} />
        <ReactButton reaction={actions.reaction} onReact={actions.onReact} />
      </div>
      {actions.reaction ? <ReactionChip emoji={actions.reaction} onRemove={() => actions.onReact(null)} /> : null}
      {actions.completedAt ? <LocalDateTime value={actions.completedAt} className="work-bubble-time" timeOnly fallback="" /> : null}
    </div>
  );
}

/** The emoji of bots on a message of the person. */
export function BotReactionChips({ reactions }: { reactions: BotReaction[] }) {
  return (
    <div className="chat-bot-reactions">
      {reactions.map((reaction) => (
        <Tooltip key={reaction.botId} content={`${reaction.name} reacted`}>
          <Badge variant="secondary" className="min-h-7 px-2.5 text-ui-body" role="img" tabIndex={0} aria-label={`${reaction.name} reacted ${reaction.emoji}`}>
            <span aria-hidden="true">{reaction.emoji}</span>
          </Badge>
        </Tooltip>
      ))}
    </div>
  );
}

function ReactionChip({ emoji, onRemove }: { emoji: string; onRemove: () => void }) {
  return (
    <Tooltip content="Remove reaction">
      <Button variant="secondary" size="sm" className="chat-reaction-chip" aria-label={`Remove reaction ${emoji}`} onClick={onRemove}>
        {emoji}
      </Button>
    </Tooltip>
  );
}
