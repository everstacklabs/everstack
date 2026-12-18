"use client"

import * as React from "react"
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
} from "lucide-react"
import { DayButton, DayPicker, getDefaultClassNames } from "react-day-picker"

import { cn } from "../../lib/utils.js"
import { Button, buttonVariants } from "./button"

function Calendar({
  className,
  classNames,
  showOutsideDays = true,
  captionLayout = "label",
  buttonVariant = "ghost",
  formatters,
  components,
  ...props
}: React.ComponentProps<typeof DayPicker> & {
  buttonVariant?: React.ComponentProps<typeof Button>["variant"]
}) {
  const defaultClassNames = getDefaultClassNames()

  return (
    <DayPicker
      showOutsideDays={showOutsideDays}
      className={cn(
        "bg-background group/calendar pt-3 min-w-[250px] [--cell-size:--spacing(6)] [[data-slot=card-content]_&]:bg-transparent [[data-slot=popover-content]_&]:bg-transparent",
        String.raw`rtl:**:[.rdp-button\_next>svg]:rotate-180`,
        String.raw`rtl:**:[.rdp-button\_previous>svg]:rotate-180`,
        className
      )}
      captionLayout={captionLayout}
      formatters={{
        formatMonthDropdown: (date) =>
          date.toLocaleString("default", { month: "short" }),
        ...formatters,
      }}
      classNames={{
        root: cn("w-fit", defaultClassNames.root),
        months: cn(
          "flex gap-4 flex-col md:flex-row relative",
          defaultClassNames.months
        ),
        month: cn("flex flex-col w-full gap-4", defaultClassNames.month),
        nav: cn(
          "flex items-center gap-1 w-full absolute top-0 inset-x-0 justify-between",
          defaultClassNames.nav
        ),
        button_previous: cn(
          buttonVariants({ variant: buttonVariant }),
          "size-(--cell-size) aria-disabled:opacity-50 p-0 select-none",
          defaultClassNames.button_previous
        ),
        button_next: cn(
          buttonVariants({ variant: buttonVariant }),
          "size-(--cell-size) aria-disabled:opacity-50 p-0 select-none",
          defaultClassNames.button_next
        ),
        month_caption: cn(
          "flex items-center justify-center h-(--cell-size) w-full px-(--cell-size)",
          defaultClassNames.month_caption
        ),
        dropdowns: cn(
          "w-full flex items-center text-sm font-medium justify-center h-(--cell-size) gap-1.5",
          defaultClassNames.dropdowns
        ),
        dropdown_root: cn(
          "relative has-focus:border-ring border border-input shadow-xs has-focus:ring-ring/50 rounded",
          defaultClassNames.dropdown_root
        ),
        dropdown: cn(
          "absolute bg-popover inset-0 opacity-0",
          defaultClassNames.dropdown
        ),
        caption_label: cn(
          "select-none font-medium",
          captionLayout === "label"
            ? "text-sm"
            : "rounded pl-2 pr-1 flex items-center gap-1 text-sm h-8 [&>svg]:text-muted-foreground [&>svg]:size-3.5",
          defaultClassNames.caption_label
        ),
        table: "w-full border-collapse",
        weekdays: cn("flex", defaultClassNames.weekdays),
        weekday: cn(
          "text-muted-foreground rounded flex-1 mx-2 font-normal text-[0.8rem] select-none",
          defaultClassNames.weekday
        ),
        week: cn("flex w-full mt-2", defaultClassNames.week),
        week_number_header: cn(
          "select-none w-(--cell-size)",
          defaultClassNames.week_number_header
        ),
        week_number: cn(
          "text-[0.8rem] select-none text-muted-foreground",
          defaultClassNames.week_number
        ),
        day: cn(
          "relative w-full h-full p-0.5 gap-1 text-center [&:first-child[data-selected=true]_button]:rounded-l-md [&:last-child[data-selected=true]_button]:rounded-r-md group/day aspect-square select-none",
          defaultClassNames.day
        ),
        range_start: cn(
          "rounded-l-md bg-brand-secondary-600 text-white",
          defaultClassNames.range_start
        ),
        range_middle: cn("bg-brand-secondary-600 text-white rounded-none", defaultClassNames.range_middle),
        range_end: cn("rounded-r-md bg-brand-secondary-600 text-white", defaultClassNames.range_end),
        outside: cn(
          "text-muted-foreground aria-selected:text-muted-foreground",
          defaultClassNames.outside
        ),
        disabled: cn(
          "text-muted-foreground opacity-50",
          defaultClassNames.disabled
        ),
        hidden: cn("invisible", defaultClassNames.hidden),
        ...classNames,
      }}
      components={{
        Root: ({ className, rootRef, ...props }) => {
          const rootProps = props as React.ComponentProps<"div">
          return (
            <div
              data-slot="calendar"
              ref={rootRef as React.Ref<HTMLDivElement>}
              className={cn(className)}
              {...rootProps}
            />
          )
        },
        Chevron: ({ className, orientation, ...props }) => {
          if (orientation === "left") {
            return (
              <ChevronLeftIcon className={cn("size-4", className)} {...props} />
            )
          }

          if (orientation === "right") {
            return (
              <ChevronRightIcon
                className={cn("size-4", className)}
                {...props}
              />
            )
          }

          return (
            <ChevronDownIcon className={cn("size-4", className)} {...props} />
          )
        },
        DayButton: CalendarDayButton,
        WeekNumber: ({ children, ...props }) => {
          return (
            <td {...(props as React.ComponentProps<"td">)}>
              <div className="flex size-(--cell-size) items-center justify-center text-center">
                {children}
              </div>
            </td>
          )
        },
        ...components,
      }}
      {...props}
    />
  )
}

function CalendarDayButton({
  className,
  day,
  modifiers,
  ...props
}: React.ComponentProps<typeof DayButton>) {
  const defaultClassNames = getDefaultClassNames()

  const ref = React.useRef<HTMLButtonElement>(null)
  React.useEffect(() => {
    if (modifiers.focused) ref.current?.focus()
  }, [modifiers.focused])

  return (
    <Button
      ref={ref}
      variant="ghost"
      size="icon"
      data-day={day.date.toLocaleDateString()}
      data-selected-single={
        modifiers.selected &&
        !modifiers.range_start &&
        !modifiers.range_end &&
        !modifiers.range_middle
      }
      data-today={modifiers.today}
      data-today-only={
        modifiers.today &&
        !modifiers.range_start &&
        !modifiers.range_middle &&
        !modifiers.range_end
      }
      data-range-start={modifiers.range_start}
      data-range-end={modifiers.range_end}
      data-range-middle={modifiers.range_middle}
      className={cn(
        "data-[selected-single=true]:bg-brand-secondary-500 rounded data-[selected-single=true]:text-primary-foreground data-[range-middle=true]:bg-accent data-[range-middle=true]:text-accent-foreground data-[range-start=true]:bg-brand-secondary-600 data-[range-start=true]:text-primary-foreground data-[range-end=true]:bg-brand-secondary-600 data-[range-end=true]:text-primary-foreground data-[today-only=true]:bg-brand-secondary-800 data-[today-only=true]:text-white light:data-[today-only=true]:bg-brand-main-700 light:data-[today-only=true]:text-brand-main-50 data-[today-only=true]:rounded group-data-[focused=true]/day:border-ring group-data-[focused=true]/day:ring-0/50 dark:hover:text-accent-foreground hover:rounded-sm hover:bg-brand-secondary-500/50 light:hover:bg-brand-main-700 flex aspect-square size-auto w-full min-w-(--cell-size) flex-col gap-1 leading-none font-normal group-data-[focused=true]/day:relative group-data-[focused=true]/day:z-10 group-data-[focused=true]/day:ring-[0px] data-[range-end=true]:rounded data-[range-end=true]:rounded-r-md data-[range-middle=true]:rounded-none data-[range-start=true]:rounded-l-md [&>span:not([data-button-label])]:text-xs [&>span:not([data-button-label])]:opacity-70",
        defaultClassNames.day,
        className
      )}
      {...(props as React.ComponentProps<typeof Button>)}
    />
  )
}

// A month is a calendar period, independent of the browser's time zone.
// Use YYYY-MM throughout so the first day cannot slip into the prior month.
function MonthCalendar({
  value,
  min,
  max,
  onSelect,
}: {
  value: string
  min: string
  max: string
  onSelect: (month: string) => void
}) {
  const [year, setYear] = React.useState(Number(value.slice(0, 4)))
  const [focusedMonth, setFocusedMonth] = React.useState(Number(value.slice(5)) - 1)
  const grid = React.useRef<HTMLDivElement>(null)
  const month = (index: number) => `${year}-${String(index + 1).padStart(2, "0")}`
  const first = year === Number(min.slice(0, 4)) ? Number(min.slice(5)) - 1 : 0
  const last = year === Number(max.slice(0, 4)) ? Number(max.slice(5)) - 1 : 11
  const active = Math.min(last, Math.max(first, focusedMonth))
  const current = new Date().toISOString().slice(0, 7)

  return (
    <div data-slot="calendar" className="w-60 max-w-full">
      <div className="mb-2 flex items-center justify-between">
        <Button type="button" variant="transparent" size="icon" className="size-7"
          aria-label="Previous year" disabled={year <= Number(min.slice(0, 4))}
          onClick={() => setYear(year - 1)}>
          <ChevronLeftIcon aria-hidden />
        </Button>
        <span aria-live="polite" className="text-sm font-medium tabular-nums">{year}</span>
        <Button type="button" variant="transparent" size="icon" className="size-7"
          aria-label="Next year" disabled={year >= Number(max.slice(0, 4))}
          onClick={() => setYear(year + 1)}>
          <ChevronRightIcon aria-hidden />
        </Button>
      </div>
      <div ref={grid} role="group" aria-label={String(year)} className="grid grid-cols-3 gap-1">
        {Array.from({ length: 12 }, (_, index) => {
          const key = month(index)
          const date = new Date(Date.UTC(year, index, 1))
          return (
            <Button
              key={index}
              type="button"
              variant="transparent"
              className="h-8 px-1 text-[13px] font-normal"
              aria-label={date.toLocaleDateString(undefined, { month: "long", year: "numeric", timeZone: "UTC" })}
              aria-pressed={value === key}
              data-selected-single={value === key}
              data-today-only={current === key && value !== key}
              disabled={key < min || key > max}
              tabIndex={index === active ? 0 : -1}
              onFocus={() => setFocusedMonth(index)}
              onClick={() => onSelect(key)}
              onKeyDown={(event) => {
                const targets: Record<string, number> = {
                  ArrowLeft: index - 1, ArrowRight: index + 1,
                  ArrowUp: index - 3, ArrowDown: index + 3, Home: first, End: last,
                }
                const next = targets[event.key]
                if (next === undefined) return
                event.preventDefault()
                grid.current?.querySelectorAll("button")[Math.max(first, Math.min(last, next))]?.focus()
              }}
            >
              {date.toLocaleDateString(undefined, { month: "short", timeZone: "UTC" })}
            </Button>
          )
        })}
      </div>
    </div>
  )
}

export { Calendar, CalendarDayButton, MonthCalendar }
