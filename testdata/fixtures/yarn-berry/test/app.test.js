const assert = require("node:assert/strict");
const { describe, it } = require("node:test");
const { hello } = require("../app.js");

describe("app", () => {
  it("says hello", () => {
    assert.equal(hello(), "hello");
  });
});
