# OpenNeko UI system

OpenNeko uses one calm interaction language across product surfaces. Page CSS may compose layouts, but common controls belong in this directory.

These are custom shadcn components, not untouched registry copies. `components.json` uses the Radix Nova registry; registry components are adapted to OpenNeko tokens, typography, motion, and stable `data-ui-*` contracts. Add new primitives with the shadcn CLI, then review and customize the generated source. Do not overwrite an existing component from the registry.

## Action hierarchy

- `primary`: the single main action in a working region.
- `secondary`: ordinary visible actions.
- `ghost`: low-emphasis or icon-only actions.
- `danger`: destructive actions; never disguise these as secondary.
- Put related controls in `ActionGroup`. Move destructive or infrequent row actions into `OverflowMenu` when space is tight.

Use `Button`, `IconButton`, `ButtonLink`, or `buttonClassName` instead of creating page-local button chrome. Desktop sizes are intentionally compact; all shared controls expand to a 44px minimum target on phone widths and coarse pointers.

Use the default 40px button size beside inputs and selects. Reserve 32px actions for compact rows, not form toolbars. Put hints below the whole form row when they would otherwise misalign adjacent controls.

## Surface and spacing

- Use `PageHeading` without a tinted background, shadow, or sticky panel. Titles and content share `--page-gutter` (32px desktop, 16px phone).
- Use `Card` or the existing family panel with the shared radius, white surface, and `--panel-padding` (24px desktop, 18px phone). Do not add a second decorated background inside a panel without a semantic reason.
- Search groups and composers own their outer focus treatment; do not draw a second outline on their inner field. Standalone fields and buttons retain visible keyboard focus.
- Keep metadata in sentence case. Counts must remain fully readable rather than shrink or truncate.

## Cards, rows and sections

Every box, list and section heading uses one of these three compositions. Page CSS may set layout (grid, gap, width) on them. It must not draw a border, a radius or a background of its own.

- `Card` is the one surface. It has one radius (`--radius`), one hairline border and no shadow.
  - `variant="default"`: a white panel for a self-contained item or form.
  - `variant="inset"`: a quiet grey box inside a white panel, for a token, a code sample or read-only detail.
  - `variant="interactive"`: a whole card that is one link. Use `as={Link}` and `href`. It shows a hover wash and a focus ring.
  - `padding="default"` (`--panel-padding`), `padding="compact"` (16px) for small cards in a feed or a side panel, `padding="none"` when the content sets its own padding.
- `RowList` and `Row` show a list of like items with a hairline between rows. Each `Row` has a `title`, an optional `meta` line below it, an optional `leading` picture and optional `trailing` controls. A row is at least 44px high.
  - `<RowList framed>` puts the rows in one card. Use it in panels and beside other cards.
  - `<RowList>` with no frame is for a page that is itself a list, below a `Section` heading.
  - Give `Row` an `href` to make the whole row a link; add `download` for a file. Give it `onSelect` to make the whole row a button that opens a detail view. Put any other element inside a plain `li` when a row needs custom content, such as a `Disclosure`.
- `Section` is a titled block: the heading, an optional `description` line and an optional `action`. It labels the `section` element for screen readers.
  - `variant="default"`: a display heading with a hairline below, for the sections of a page.
  - `variant="label"`: a small grey heading with no line, for groups inside a narrow side panel.
  - Use `SectionHeader` alone when the wrapper element is not a `section`.

Do not put a card inside a card. Use `RowList` inside a `Card padding="none"`, or `variant="inset"` for a box inside a panel.

## Selection and input

Portalled sheets and confirmations own viewport positioning; shared overlay/menu stacking lives in `_ui.css`, above the rail, header, and workflow inspector. Consumer classes must not override their `position` or `z-index`. Never position or stack every `body > *`: Radix appends portals there. Scroll locking must preserve the responsive rail offset. The design-system browser gate checks these contracts at desktop, tablet, and phone widths, including nested confirmation and navigation sheets.

- Use `Tabs` for switching content views.
- Use `SegmentedControl` for filters or a choice within one view.
- Use `Checkbox` for boolean settings so control size, accent, focus, label typography, and disabled states stay aligned.
- Use `Switch` for an on/off state that takes effect at once, such as a routine that runs or is paused. Give it an `aria-label`.
- Use `Field` with `Input`, `Textarea`, or `NativeSelect` for labelled form controls.
- Use `Disclosure` for secondary detail that would otherwise make a page difficult to scan.
- Use `Popover` for a small form that floats over the page, such as a list filter. It portals like menus and keeps the page layout still.
- Use `Tooltip` for a short hint on hover or keyboard focus: the name of an icon-only control, or the full text of a truncated title. Wrap one element: `<Tooltip content="Close the panel"><Button …/></Tooltip>`. `IconButton` shows its `label` as a tooltip; pass `tooltip` for other text. Use `title=` only as a prop of a component, such as `Disclosure` or `EmptyState`. A tooltip does not show on touch screens, so never put needed information only in a tooltip.
- Use `LocalDateTime` for timestamps in the browser's time zone.
- Use `SearchInput` for instant filtering on row-heavy indexes so search geometry and labelling stay consistent.
- Use `SkeletonList` while a list loads. Match the variant to the final layout so content does not shift when it arrives.

## Status and density

Use `Badge` for compact row status. Use plain sentence-case state text when a larger card needs quieter metadata. Do not pair a decorative dot with narrow, letter-spaced text or force status into a fixed-width gutter.

Preserve this hierarchy at every breakpoint:

1. title and orientation;
2. working content;
3. one clear primary action;
4. secondary detail on demand.

Bespoke controls are reserved for interactions whose behavior is genuinely unique, such as the Work composer, chat composer, navigation rail, and timeline playback—not for ordinary buttons, fields, tabs, or menus.

## Change contract

For every UI PR, add a reuse map before implementation:

| Surface need             | Canonical component or token | Verification                                                            |
| ------------------------ | ---------------------------- | ----------------------------------------------------------------------- |
| Example: boolean setting | `Checkbox`                   | 16px control, accent, focus, disabled and phone tap target checked live |

Run `pnpm ui:check` from the repository root. It checks every page component and every file in `app/styles` against `scripts/web-design-system-baseline.json`. A count may not go up: raw native controls, page-local control styles, literal colors, handcrafted status pills, menu items with no icon, hand-made notice boxes, `title=` tooltips, browser dialogs, raw `label`/`table`/`h1`, clickable non-controls, fixed inline styles, raw CSS radius/shadow/size/weight/colour, and hand-made card rules. When you lower a count, run `pnpm ui:check --update-baseline` and commit the baseline. If an interaction is genuinely unique, add a specific `data-ui-bespoke-reason` and document why none of the shared primitives can represent it.
