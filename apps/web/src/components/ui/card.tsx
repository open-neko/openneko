import type { ComponentProps, ComponentPropsWithoutRef, ElementType } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

export const cardVariants = cva("min-w-0 rounded-card border border-border shadow-soft", {
  variants: {
    variant: {
      default: "bg-card",
      inset: "bg-neutral-soft",
      interactive:
        "block bg-card text-text no-underline transition-colors hover:border-accent/40 hover:bg-neutral-soft focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent",
    },
    padding: {
      default: "p-[var(--panel-padding)]",
      compact: "p-4",
      none: "overflow-hidden p-0",
    },
  },
  defaultVariants: { variant: "default", padding: "default" },
});

type CardProps<T extends ElementType> = {
  as?: T;
  className?: string;
} & VariantProps<typeof cardVariants> &
  Omit<ComponentProps<T>, "as" | "className">;

export function Card<T extends ElementType = "div">({
  as,
  variant,
  padding,
  className,
  ...props
}: CardProps<T>) {
  const Component = (as ?? "div") as ElementType;
  return (
    <Component
      data-slot="card"
      data-variant={variant ?? "default"}
      className={cn(cardVariants({ variant, padding }), className)}
      {...props}
    />
  );
}

export function CardHeader({
  className,
  ...props
}: ComponentPropsWithoutRef<"div">) {
  return (
    <div
      data-slot="card-header"
      className={cn("grid gap-1.5", className)}
      {...props}
    />
  );
}

export function CardTitle({
  className,
  ...props
}: ComponentPropsWithoutRef<"h3">) {
  return (
    <h3
      data-slot="card-title"
      className={cn("text-ui-section", className)}
      {...props}
    />
  );
}

export function CardDescription({
  className,
  ...props
}: ComponentPropsWithoutRef<"p">) {
  return (
    <p
      data-slot="card-description"
      className={cn("text-ui-body-sm text-text2", className)}
      {...props}
    />
  );
}

export function CardContent({
  className,
  ...props
}: ComponentPropsWithoutRef<"div">) {
  return (
    <div
      data-slot="card-content"
      className={cn("min-w-0", className)}
      {...props}
    />
  );
}

export function CardFooter({
  className,
  ...props
}: ComponentPropsWithoutRef<"div">) {
  return (
    <div
      data-slot="card-footer"
      className={cn("flex items-center gap-2", className)}
      {...props}
    />
  );
}
