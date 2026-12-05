import { create } from "@bufbuild/protobuf";
import { screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithProviders } from "../../test/render";
import { SummaryDashboardResponse_DayStatusBucketSchema } from "../../../gen/ts/v1/service_pb";
import { HistoryStrip } from "./HistoryStrip";

it("labels retained-history removals separately from genuinely missed days", () => {
  const day = Date.UTC(2026, 10, 25);
  renderWithProviders(
    <HistoryStrip
      buckets={[
        create(SummaryDashboardResponse_DayStatusBucketSchema, {
          timestampMs: BigInt(day),
          retentionRemoved: 1n,
        }),
        create(SummaryDashboardResponse_DayStatusBucketSchema, {
          timestampMs: BigInt(day + 86_400_000),
          overdue: true,
        }),
      ]}
    />,
  );
  expect(
    screen.getByText(/1 days missed · 1 removed by retention/),
  ).toBeVisible();
  expect(screen.getByText("Removed by retention")).toBeVisible();
});
