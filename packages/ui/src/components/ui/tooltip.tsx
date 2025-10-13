"use client";

import * as React from "react";
import * as TooltipPrimitive from "@radix-ui/react-tooltip";
import { cn } from "../../lib/utils.js";

export function TooltipProvider({ children }: { children: React.ReactNode }) {
  return (
    <TooltipPrimitive.Provider delayDuration={150}>
      {children}
    </TooltipPrimitive.Provider>
  );
}

export interface TooltipProps
  extends Omit<TooltipPrimitive.TooltipContentProps, "content"> {
  content:
  | React.ReactNode
  | string
  | ((props: { setOpen: (open: boolean) => void }) => React.ReactNode);
  contentClassName?: string;
  disabled?: boolean;
  disableHoverableContent?: TooltipPrimitive.TooltipProps["disableHoverableContent"];
  delayDuration?: TooltipPrimitive.TooltipProps["delayDuration"];
  children: React.ReactNode;
}

export function Tooltip({
  children,
  content,
  contentClassName,
  disabled,
  side = "top",
  disableHoverableContent,
  delayDuration = 0,
  ...rest
}: TooltipProps) {
  const [open, setOpen] = React.useState(false);

  return (
    <TooltipPrimitive.Root
      open={disabled ? false : open}
      onOpenChange={setOpen}
      delayDuration={delayDuration}
      disableHoverableContent={disableHoverableContent}
    >
      <TooltipPrimitive.Trigger
        asChild
        onClick={() => {
          setOpen(true);
        }}
        onBlur={() => {
          setOpen(false);
        }}
      >
        {children}
      </TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content
          sideOffset={8}
          side={side}
          className={cn(
            "data-[state=delayed-open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=delayed-open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=delayed-open]:zoom-in-95 pointer-events-auto z-[99] items-center overflow-hidden rounded-xl border border-brand-main-500 bg-brand-main-600 shadow-sm",
            contentClassName
          )}
          collisionPadding={8}
          {...rest}
        >
          {typeof content === "string" ? (
            <span
              className={cn(
                "block max-w-xs text-pretty px-4 py-2 text-center text-sm text-white"
              )}
            >
              {content}
            </span>
          ) : typeof content === "function" ? (
            content({ setOpen })
          ) : (
            content
          )}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  );
}

export function TooltipContent({
  title,
  cta,
  href,
  target,
  onClick,
}: {
  title: React.ReactNode;
  cta?: string;
  href?: string;
  target?: string;
  onClick?: () => void;
}) {
  return (
    <div className="flex max-w-xs flex-col items-center space-y-3 p-4 text-center">
      <p className="text-sm text-white">{title}</p>
      {cta &&
        (href ? (
          <a
            href={href}
            {...(target ? { target } : {})}
            className="flex h-9 w-full items-center justify-center whitespace-nowrap rounded-lg border border-brand-secondary-500 bg-brand-secondary-200 px-4 text-sm font-medium text-brand-secondary-800 hover:bg-brand-secondary-400"
          >
            {cta}
          </a>
        ) : onClick ? (
          <button
            onClick={onClick}
            className="flex h-9 w-full items-center justify-center whitespace-nowrap rounded-lg border border-brand-secondary-500 bg-brand-secondary-200 px-4 text-sm font-medium text-brand-secondary-800 hover:bg-brand-secondary-400"
          >
            {cta}
          </button>
        ) : null)}
    </div>
  );
}

export function SimpleTooltipContent({
  title,
  cta,
  href,
}: {
  title: string;
  cta?: string;
  href?: string;
}) {
  return (
    <div className="max-w-xs px-4 py-2 text-center text-sm text-white">
      {title}
      {cta && href && (
        <>
          {" "}
          <a
            href={href}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => e.stopPropagation()}
            className="inline-flex text-brand-main-200 underline underline-offset-4 hover:text-white"
          >
            {cta}
          </a>
        </>
      )}
    </div>
  );
}

