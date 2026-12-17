"use client";

import { Switch as SwitchPrimitive } from "radix-ui";
import { forwardRef, type ComponentPropsWithoutRef } from "react";
import { cn } from "@/lib/cn";

/** An on/off control for a setting that takes effect at once. It needs an `aria-label` or a label that points to it. */
export const Switch = forwardRef<HTMLButtonElement, ComponentPropsWithoutRef<typeof SwitchPrimitive.Root>>(
  function Switch({ className, ...props }, ref) {
    return (
      <SwitchPrimitive.Root
        ref={ref}
        data-slot="switch"
        data-ui-switch=""
        className={cn(
          "relative inline-flex h-5 w-9 shrink-0 items-center rounded-full bg-text3 outline-none transition-colors",
          "data-[state=checked]:bg-accent",
          "focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-card",
          "disabled:cursor-not-allowed disabled:opacity-60",
          "after:absolute after:-inset-3 after:content-['']",
          className,
        )}
        {...props}
      >
        <SwitchPrimitive.Thumb
          data-slot="switch-thumb"
          className="block size-4 translate-x-0.5 rounded-full bg-card shadow-sm transition-transform data-[state=checked]:translate-x-[18px]"
        />
      </SwitchPrimitive.Root>
    );
  },
);
