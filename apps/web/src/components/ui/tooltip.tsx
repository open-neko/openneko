"use client";

import * as React from "react";
import { Slot, Tooltip as TooltipPrimitive } from "radix-ui";
import { cn } from "@/lib/cn";

function TooltipProvider({
  delayDuration = 300,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Provider>) {
  return <TooltipPrimitive.Provider data-slot="tooltip-provider" delayDuration={delayDuration} {...props} />;
}

function TooltipRoot(props: React.ComponentProps<typeof TooltipPrimitive.Root>) {
  return (
    <TooltipProvider>
      <TooltipPrimitive.Root data-slot="tooltip" {...props} />
    </TooltipProvider>
  );
}

function TooltipTrigger(props: React.ComponentProps<typeof TooltipPrimitive.Trigger>) {
  return <TooltipPrimitive.Trigger {...props} />;
}

function TooltipContent({
  className,
  sideOffset = 6,
  children,
  ...props
}: React.ComponentProps<typeof TooltipPrimitive.Content>) {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Content
        data-slot="tooltip-content"
        sideOffset={sideOffset}
        collisionPadding={8}
        className={cn(
          "max-w-[min(320px,calc(100vw-16px))] origin-(--radix-tooltip-content-transform-origin) rounded-control bg-text px-2.5 py-1.5 font-body text-ui-caption leading-[var(--leading-compact)] text-bg text-balance shadow-lift duration-150 data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95 motion-reduce:animate-none",
          className,
        )}
        {...props}
      >
        {children}
      </TooltipPrimitive.Content>
    </TooltipPrimitive.Portal>
  );
}

type TooltipProps = Omit<React.ComponentPropsWithoutRef<typeof TooltipPrimitive.Trigger>, "content"> & {
  content: React.ReactNode;
  side?: React.ComponentProps<typeof TooltipPrimitive.Content>["side"];
  align?: React.ComponentProps<typeof TooltipPrimitive.Content>["align"];
  children: React.ReactElement;
};

const Tooltip = React.forwardRef<HTMLButtonElement, TooltipProps>(function Tooltip(
  { content, side, align, children, ...props },
  forwardedRef,
) {
  const trigger = React.useRef<HTMLButtonElement | null>(null);
  const [open, setOpen] = React.useState(false);
  const ref = React.useCallback(
    (node: HTMLButtonElement | null) => {
      trigger.current = node;
      if (typeof forwardedRef === "function") forwardedRef(node);
      else if (forwardedRef) forwardedRef.current = node;
    },
    [forwardedRef],
  );
  if (content === null || content === undefined || content === "") {
    return (
      <Slot.Root ref={forwardedRef} {...props}>
        {children}
      </Slot.Root>
    );
  }
  const onOpenChange = (next: boolean) => {
    const element = trigger.current;
    if (next && element && !element.matches(":hover") && !element.matches(":focus-visible")) return;
    setOpen(next);
  };
  return (
    <TooltipRoot open={open} onOpenChange={onOpenChange}>
      <TooltipTrigger asChild ref={ref} {...props}>
        {children}
      </TooltipTrigger>
      <TooltipContent side={side} align={align}>
        {content}
      </TooltipContent>
    </TooltipRoot>
  );
});

export { Tooltip, TooltipContent, TooltipProvider, TooltipRoot, TooltipTrigger };
