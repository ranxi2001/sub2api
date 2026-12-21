import { describe, expect, it } from "vitest";

import {
  createModelAllowlistCandidatesTracker,
} from "../modelAllowlistCandidates";

describe("modelAllowlistCandidates", () => {
  it("drops responses when an editor has closed without clearing the other editor", () => {
    const tracker = createModelAllowlistCandidatesTracker();
    const a = { mode: "create", groupID: 0, platform: "openai" } as const;
    const b = { mode: "edit", groupID: 1, platform: "openai" } as const;
    const first = tracker.next(a);
    const second = tracker.next(b);
    tracker.invalidate("edit");
    expect(tracker.isCurrent(first, a)).toBe(true);
    expect(tracker.isCurrent(second, b)).toBe(false);
  });

  it("rejects stale candidate responses after a newer platform request starts", () => {
    const tracker = createModelAllowlistCandidatesTracker();
    const first = {
      mode: "create" as const,
      groupID: 0,
      platform: "openai" as const,
    };
    const second = {
      mode: "create" as const,
      groupID: 0,
      platform: "anthropic" as const,
    };

    const firstID = tracker.next(first);
    const secondID = tracker.next(second);

    expect(tracker.isCurrent(firstID, first)).toBe(false);
    expect(tracker.isCurrent(secondID, second)).toBe(true);
  });

  it("rejects responses for a previous edit group even with the same platform", () => {
    const tracker = createModelAllowlistCandidatesTracker();
    const first = {
      mode: "edit" as const,
      groupID: 10,
      platform: "openai" as const,
    };
    const second = {
      mode: "edit" as const,
      groupID: 11,
      platform: "openai" as const,
    };

    const firstID = tracker.next(first);
    tracker.next(second);

    expect(tracker.isCurrent(firstID, first)).toBe(false);
  });

  it("tracks create and edit requests independently", () => {
    const tracker = createModelAllowlistCandidatesTracker();
    const editRequest = {
      mode: "edit" as const,
      groupID: 10,
      platform: "openai" as const,
    };
    const createRequest = {
      mode: "create" as const,
      groupID: 0,
      platform: "anthropic" as const,
    };

    const editID = tracker.next(editRequest);
    tracker.next(createRequest);

    expect(tracker.isCurrent(editID, editRequest)).toBe(true);
  });
});
