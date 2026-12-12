import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { cn } from "./utils.ts";

describe("cn utility", () => {
  it("merges conditional classes and resolves Tailwind conflicts", () => {
    assert.equal(
      cn("px-2 py-1", "px-4", false && "hidden", "text-sm"),
      "py-1 px-4 text-sm"
    );
  });

  it("handles empty and undefined inputs cleanly", () => {
    assert.equal(cn(undefined, null, "", "rounded-lg"), "rounded-lg");
  });
});
