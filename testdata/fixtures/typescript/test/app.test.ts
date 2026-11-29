import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { hello } from "../app.ts";

describe("app", () => {
  it("says hello", () => {
    assert.equal(hello(), "hello");
  });
});
