import { describe, expect, it } from "vitest";

import {
  addCustomModelAllowlistItem,
  type ModelAllowlistAddError,
} from "../groupModelAllowlist";

import {
  buildModelAllowlistConfig,
  clearModelAllowlistSelection,
  matchesModelAllowlistSearch,
  previewModelAllowlist,
  createModelAllowlistState,
  hydrateModelAllowlistState,
  invertModelAllowlistSelection,
  moveModelAllowlistItem,
  selectAllModelAllowlistItems,
  setModelAllowlistCandidates,
  toggleModelAllowlistItem,
} from "../groupModelAllowlist";

describe("groupModelAllowlist", () => {
  it("selects all default candidates for a new disabled config", () => {
    const state = createModelAllowlistState();

    setModelAllowlistCandidates(state, ["gpt-5.5", "gpt-5.4"]);

    expect(state.enabled).toBe(false);
    expect(state.items).toEqual([
      { id: "gpt-5.5", selected: true },
      { id: "gpt-5.4", selected: true },
    ]);
  });

  it("keeps saved selections and marks new candidates as unselected when editing", () => {
    const state = createModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5", "gpt-5.4"],
    });

    setModelAllowlistCandidates(state, ["gpt-5.4", "legacy-gpt", "gpt-5.5"]);

    expect(state.enabled).toBe(true);
    expect(state.items).toEqual([
      { id: "gpt-5.5", selected: true },
      { id: "gpt-5.4", selected: true },
      { id: "legacy-gpt", selected: false },
    ]);
  });

  it("preserves explicitly unselected saved candidates when candidates refresh", () => {
    const state = createModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5"],
    });

    setModelAllowlistCandidates(state, ["gpt-5.5", "gpt-5.4"]);

    expect(state.items).toEqual([
      { id: "gpt-5.5", selected: true },
      { id: "gpt-5.4", selected: false },
    ]);
  });

  it("builds config with selected models in current display order", () => {
    const state = hydrateModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5", "gpt-5.4", "legacy-gpt"],
    }, ["gpt-5.5", "gpt-5.4", "legacy-gpt"]);

    toggleModelAllowlistItem(state, "legacy-gpt");
    moveModelAllowlistItem(state, 1, 0);

    expect(buildModelAllowlistConfig(state)).toEqual({
      enabled: true,
      models: ["gpt-5.4", "gpt-5.5"],
    });
  });

  it("keeps selected models in payload even when disabled so reopening can restore choices", () => {
    const state = hydrateModelAllowlistState({
      enabled: false,
      models: ["gpt-5.5"],
    }, ["gpt-5.5", "gpt-5.4"]);

    expect(buildModelAllowlistConfig(state)).toEqual({
      enabled: false,
      models: ["gpt-5.5"],
    });
  });

  it("preserves saved models when candidates have not loaded yet", () => {
    const state = createModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5", "gpt-5.4"],
    });

    expect(buildModelAllowlistConfig(state)).toEqual({
      enabled: true,
      models: ["gpt-5.5", "gpt-5.4"],
    });
  });

  it("selects all candidate models from the toolbar action", () => {
    const state = hydrateModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5"],
    }, ["gpt-5.5", "gpt-5.4", "gpt-5.4-mini"]);

    selectAllModelAllowlistItems(state);

    expect(state.items).toEqual([
      { id: "gpt-5.5", selected: true },
      { id: "gpt-5.4", selected: true },
      { id: "gpt-5.4-mini", selected: true },
    ]);
  });

  it("inverts selected models from the toolbar action", () => {
    const state = hydrateModelAllowlistState({
      enabled: true,
      models: ["gpt-5.5"],
    }, ["gpt-5.5", "gpt-5.4", "gpt-5.4-mini"]);

    invertModelAllowlistSelection(state);

    expect(state.items).toEqual([
      { id: "gpt-5.5", selected: false },
      { id: "gpt-5.4", selected: true },
      { id: "gpt-5.4-mini", selected: true },
    ]);
  });
});

describe("addCustomModelAllowlistItem", () => {
  const state = () => createModelAllowlistState({ enabled: true, models: ["gpt-5.4"] });

  it("appends a trimmed entry as selected", () => {
    const s = state();
    expect(addCustomModelAllowlistItem(s, "  claude-sonnet-4.5  ")).toBeNull();
    expect(s.items.at(-1)).toEqual({ id: "claude-sonnet-4.5", selected: true });
  });

  it("accepts trailing wildcard entries", () => {
    const s = state();
    expect(addCustomModelAllowlistItem(s, "gpt-5.5-*")).toBeNull();
    expect(s.items.at(-1)?.id).toBe("gpt-5.5-*");
  });

  it("rejects blank input", () => {
    expect(addCustomModelAllowlistItem(state(), "   ")).toBe<ModelAllowlistAddError>("empty");
  });

  it("appends wildcards at any position without discarding saved rules while candidates load", () => {
    const s = state();
    expect(addCustomModelAllowlistItem(s, "gpt-*-5.4")).toBeNull();
    expect(addCustomModelAllowlistItem(s, "*codex")).toBeNull();
    expect(addCustomModelAllowlistItem(s, "gpt-*-codex-*")).toBeNull();
    expect(buildModelAllowlistConfig(s).models).toEqual(["gpt-5.4", "gpt-*-5.4", "*codex", "gpt-*-codex-*"]);
  });

  it("rejects duplicates case-insensitively", () => {
    const s = state();
    expect(addCustomModelAllowlistItem(s, "GPT-5.4")).toBe<ModelAllowlistAddError>("duplicate");
  });
});


describe("publication selection", () => {
  it("keeps existing rules editable while candidate loading is pending or unavailable", () => {
    const state = createModelAllowlistState({ enabled: true, models: ["Astra", "astra", "legacy-*"] });
    expect(state.items.map(item => item.id)).toEqual(["Astra", "legacy-*"]);
    toggleModelAllowlistItem(state, "Astra");
    expect(addCustomModelAllowlistItem(state, "new-rule")).toBeNull();
    setModelAllowlistCandidates(state, ["ASTRA", "new-rule", "Legacy-a", "future"]);
    expect(buildModelAllowlistConfig(state).models).toEqual(["legacy-*", "new-rule"]);
    expect(previewModelAllowlist(state).matches).toEqual(["Legacy-a", "new-rule"]);
    expect(state.items.filter(item => item.id.toLowerCase() === "astra")).toHaveLength(1);
  });

  it("requires non-overlapping star parts and preserves literal characters and case-insensitive matching", () => {
    const state = hydrateModelAllowlistState(
      { enabled: true, models: ["abc*bc", "Gpt-**-test.1", "front-*cd*-end"] },
      ["abc", "abcbc", "gpt-a-test.1", "gpt-a-test-1", "FRONT-abcd-end", "front-xyz-end", "gpt-*"],
    );
    expect(previewModelAllowlist(state).matches).toEqual(["abcbc", "gpt-a-test.1", "FRONT-abcd-end"]);
    setModelAllowlistCandidates(state, ["other"]);
    expect(previewModelAllowlist(state).matches).toEqual([]);
  });

  it("identifies the first matching wildcard without duplicating the candidate", () => {
    const state = hydrateModelAllowlistState(
      { enabled: true, models: ["Luna-*", "*-v2", "luna-v2", "solo"] },
      ["luna-v2", "LUNA-v2", "luna-v1", "solo", "other", "wild-*"],
    );
    const { matches, covered } = previewModelAllowlist(state);
    expect(matches).toEqual(["luna-v2", "luna-v1", "solo"]);
    expect(covered.get("luna-v2")).toBe("Luna-*");
    expect(covered.has("solo")).toBe(false);
    toggleModelAllowlistItem(state, "Luna-*");
    expect(previewModelAllowlist(state).covered.get("luna-v2")).toBe("*-v2");
  });

  it("searches without changing selection and clear applies to all", () => {
    const state = hydrateModelAllowlistState({ enabled: true, models: ["gpt-a", "claude-*"] }, ["gpt-a", "claude-b"]);
    expect(state.items.filter(item => matchesModelAllowlistSearch(item.id, " GPT ")).map(item => item.id)).toEqual(["gpt-a"]);
    expect(buildModelAllowlistConfig(state).models).toEqual(["gpt-a", "claude-*"]);
    expect(previewModelAllowlist(state).matches).toEqual(["gpt-a", "claude-b"]);
    clearModelAllowlistSelection(state);
    expect(previewModelAllowlist(state).matches).toEqual([]);
    expect(buildModelAllowlistConfig(state).models).toEqual([]);
    selectAllModelAllowlistItems(state);
    expect(buildModelAllowlistConfig(state).models).toEqual(["gpt-a", "claude-*", "claude-b"]);
  });
  it("treats regexp punctuation literally in wildcard estimates", () => {
    const state = hydrateModelAllowlistState({ enabled: true, models: ["model.a*"] }, ["model.a-v2", "modelXa-v2"]);
    expect(previewModelAllowlist(state).matches).toEqual(["model.a-v2"]);
  });
  it("does not silently select new candidates for an enabled empty legacy policy", () => {
    const state = hydrateModelAllowlistState({ enabled: true, models: [] }, ["new-model"]);
    expect(buildModelAllowlistConfig(state).models).toEqual([]);
  });
});
