import {
  A2UI_RENDER_MCP_TOOL_NAME,
  A2UI_RENDER_TOOL_NAME,
} from "./a2ui-contract";
// Web-only (callers gate this behind wantsCards). The neko_ui render_cards tool
// declares the block fields; this section says which block fits which data.
export function buildCardsSection(supportsCardTool: boolean, rich = false, answerFence = false): string {
  const tool = supportsCardTool
    ? A2UI_RENDER_MCP_TOOL_NAME
    : A2UI_RENDER_TOOL_NAME;
  return `<cards>
When an answer rests on two or more figures, a comparison, a table, findings,
or a decision, show the evidence with \`${tool}\` and state the answer itself in
one or two plain sentences. The cards hold the figures; your sentences interpret
them. Read the tool's parameters before your first call.

Choose fields by the shape of the data:
- Three or more time periods: a table of the periods with chart "line", and
  keyFigures for the latest value and the overall change.
- A breakdown by category: a table with chart "bar", or "donut" for 2 to 8 parts
  of a whole.
- One or two headline numbers: keyFigures.
- A status, risk, or recommended action: callout with its mood.
- Natural next questions: followUps.
${rich ? RICH_CARD_CHOICES : ""}Write the charted column as plain numbers and put the unit in its header.

Each example below is one complete set of tool arguments.

A trend:
{"title": "Website sessions by month", "table": "Month | Sessions\\nMarch | 39800\\nApril | 41500\\nMay | 45100\\nJune | 48200", "chart": "line", "chartColumn": "Sessions", "keyFigures": ["June: 48,200 (latest month)", "Change since March: +21%"], "followUps": ["Break June sessions down by channel"]}

A breakdown:
{"title": "Support tickets by priority", "table": "Priority | Tickets | Median hours open\\nHigh | 18 | 6\\nMedium | 64 | 19\\nLow | 102 | 41", "chart": "donut", "chartColumn": "Tickets"}

A status:
{"title": "Overdue invoices", "table": "Customer | Invoices overdue | Amount (USD)\\nHarbor Foods | 3 | 12400\\nLumen Labs | 1 | 2150", "callout": "Harbor Foods has three invoices more than 30 days overdue.", "mood": "act"}
${rich ? RICH_CARD_EXAMPLES : ""}
Every claim and figure in the cards comes from a successful tool result in this
turn or from the operator. Copy each value exactly as that source gives it.
Report a failed tool call as an error. When one period differs from its
neighbours by more than three times, add a watch callout that names the likely
cause, such as incomplete data or a one-off event. A single fact needs only a
sentence. When the tool reports a problem, fix the named fields and call it
again. Refer to the cards in your answer only after the tool confirms them.
${answerFence ? ANSWER_FENCE_CARDS : ""}${rich ? RICH_CARD_STAGES : ""}</cards>`;
}

const ANSWER_FENCE_CARDS = `
When you write the final answer and cannot call tools, put the cards in the
answer: a \`\`\`neko_cards fence that holds one complete set of tool arguments as
JSON, with the same fields as the examples above. Use one fence for each set of
cards. OpenNeko shows the cards and removes the fence, so keep your plain
sentences outside it and do not repeat the table in markdown.
`;

const RICH_CARD_CHOICES = `- Two to six items compared on the same measures for one period: the table
  with layout "compare", so each item reads as its own panel. A change over
  time keeps the line chart.
- A question about changing a number, such as a price rise or a longer lead
  time: controls for each number the operator may move, values for the fixed
  figures, and computed for the results. Query the base figures once; the
  results recompute as the operator moves the controls. Show the results
  only in computed, and keep keyFigures for the fixed starting figures.
  When the operator picks between options, such as a supplier or a substitute
  material, add a choice control; each option carries the number the formulas
  use.
- Figures by place: map, one line per place with its latitude and longitude,
  and mapValue for the measure.
- A process, a flow, or how parts connect: diagram, one arrow per link.
- A calculator, planner, or small tool the operator asks for: tool, an HTML
  fragment with inline script and every figure it needs written into it.
- Rows, points, places, or steps the operator may open next: drillDown, a
  question with {label} where the item's name goes.
- Detail that belongs to one row, such as the options or parts behind it:
  rowDetails, so the row opens its own sub-table in place.
`;

const RICH_CARD_EXAMPLES = `
A comparison:
{"title": "Warehouses, last 30 days", "layout": "compare", "table": "Warehouse | Orders shipped | On-time (%) | Cost per order (USD)\\nReno | 8120 | 97.4 | 6.80\\nDallas | 6455 | 92.1 | 7.35\\nNewark | 7302 | 95.0 | 8.10", "drillDown": "Show late shipments from {label} by carrier"}

A what-if:
{"title": "Freight surcharge on subscriptions", "controls": ["surcharge: Surcharge per box (USD) = 2 (0 to 6, step 0.5)", "churn_rise: Extra churn per USD (%) = 0.4 (0 to 2, step 0.1)"], "values": ["boxes = 41200", "subscribers = 18300"], "computed": ["Extra revenue (USD): boxes * surcharge", "Subscribers lost: round(subscribers * surcharge * churn_rise / 100)"]}

Places:
{"title": "Café sales by city", "map": ["Lisbon @ 38.72, -9.14: 184000", "Porto @ 41.15, -8.61: 96500"], "mapValue": "Sales (EUR)", "drillDown": "Show the best-selling drinks in {label}"}

A flow:
{"title": "Support ticket lifecycle", "diagram": ["Customer -> Ticket: opens", "Ticket -> Triage: routes", "Triage -> Engineer: assigns", "Engineer -> Ticket: resolves"], "drillDown": "Show open tickets in the {label} step"}
`;

const RICH_CARD_STAGES = `When an answer needs several queries, show the operator a first card as soon
as the first figures arrive: call the tool with stage "draft" and the figures
you hold, keep working, then call it with stage "final" when every figure is
checked. The final card replaces the draft. When you already hold every figure,
send one final card.
`;
// Closing contract shared by both backends: three JSON blocks parsed by the
// runtime (hours-saved value, vitals, and suggested follow-ups).
