import type { SideNavSection } from "./components";
import type { Counts } from "./api/schemas";
import { formatCompactCount } from "./lib/format";

export type { Counts, SideNavSection };

function countLabel(value: number | undefined): string | undefined {
  return value === undefined ? undefined : formatCompactCount(value);
}

/** The Dead letter count is the number of failed jobs; it is hidden at zero. */
function deadLetterCountLabel(value: number | undefined): string | undefined {
  return value === undefined || value === 0
    ? undefined
    : formatCompactCount(value);
}

export function navigationForCounts(
  counts: Counts | undefined,
): SideNavSection[] {
  return [
    {
      items: [{ label: "Overview", to: "/", end: true }],
    },
    {
      label: "Inbox",
      items: [
        { label: "Events", to: "/events", count: countLabel(counts?.events) },
        {
          label: "Webhook endpoints",
          to: "/webhooks",
          count: countLabel(counts?.webhook_endpoints),
        },
      ],
    },
    {
      label: "Processing",
      items: [
        { label: "Jobs", to: "/jobs" },
        { label: "Queues", to: "/queues", count: countLabel(counts?.queues) },
        {
          label: "Dead letter",
          to: "/dead-letters",
          count: deadLetterCountLabel(counts?.jobs.failed),
        },
      ],
    },
    {
      label: "Routing",
      items: [
        {
          label: "Routing rules",
          to: "/routing",
          count: countLabel(counts?.routing_rules),
        },
        {
          label: "HTTP targets",
          to: "/targets",
          count: countLabel(counts?.http_targets),
        },
      ],
    },
  ];
}
