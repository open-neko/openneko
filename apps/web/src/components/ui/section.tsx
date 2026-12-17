import { useId, type ComponentPropsWithoutRef, type ReactNode } from "react";
import { cva } from "class-variance-authority";
import { cn } from "@/lib/cn";

type SectionVariant = "default" | "label";

const titleVariants = cva("m-0", {
  variants: {
    variant: {
      default: "font-display text-ui-subsection font-extrabold text-text",
      label: "font-body text-ui-body-sm font-semibold text-text2",
    },
  },
});

type SectionHeaderProps = Omit<ComponentPropsWithoutRef<"div">, "title"> & {
  title: ReactNode;
  titleId?: string;
  description?: ReactNode;
  action?: ReactNode;
  level?: 2 | 3;
  variant?: SectionVariant;
};

export function SectionHeader({
  title,
  titleId,
  description,
  action,
  level = 2,
  variant = "default",
  className,
  ...props
}: SectionHeaderProps) {
  const Heading = level === 2 ? "h2" : "h3";
  return (
    <div
      data-slot="section-header"
      className={cn(
        "flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1",
        variant === "default" && "border-b border-border pb-2",
        className,
      )}
      {...props}
    >
      <div className="grid min-w-0 flex-1 gap-1">
        <Heading id={titleId} className={titleVariants({ variant })}>
          {title}
        </Heading>
        {description ? <p className="m-0 text-ui-body-sm text-text2">{description}</p> : null}
      </div>
      {action ? <div className="flex shrink-0 items-center gap-2">{action}</div> : null}
    </div>
  );
}

type SectionProps = Omit<ComponentPropsWithoutRef<"section">, "title"> & {
  title: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  level?: 2 | 3;
  variant?: SectionVariant;
};

export function Section({
  title,
  description,
  action,
  level,
  variant = "default",
  className,
  children,
  ...props
}: SectionProps) {
  const titleId = useId();
  return (
    <section
      data-slot="section"
      aria-labelledby={titleId}
      className={cn("flex min-w-0 flex-col", variant === "default" ? "gap-3" : "gap-2", className)}
      {...props}
    >
      <SectionHeader
        title={title}
        titleId={titleId}
        description={description}
        action={action}
        level={level}
        variant={variant}
      />
      {children}
    </section>
  );
}
