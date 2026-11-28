const test = require("node:test");
const assert = require("node:assert/strict");
const { fixUrl, reelID } = require("./home.js");

const ORIGIN = "https://m.jas.pe";

test("builds the fixed URL on the current origin", () => {
  assert.equal(
    fixUrl("https://www.instagram.com/p/C7W7wLgOe18/", ORIGIN),
    "https://m.jas.pe/p/C7W7wLgOe18/"
  );
});

test("adds a scheme and keeps the query", () => {
  assert.equal(
    fixUrl("instagram.com/reel/ABC/?img_index=2&direct=0", ORIGIN),
    "https://m.jas.pe/reel/ABC/?img_index=2&direct=0"
  );
});

test("accepts m.instagram.com and instagr.am", () => {
  assert.equal(fixUrl("https://m.instagram.com/reel/ABC/", ORIGIN), "https://m.jas.pe/reel/ABC/");
  assert.equal(fixUrl("https://instagr.am/p/ABC/", ORIGIN), "https://m.jas.pe/p/ABC/");
});

test("normalises an already-fixed link to the current origin", () => {
  assert.equal(fixUrl("https://www.ddinstagram.com/p/ABC/", ORIGIN), "https://m.jas.pe/p/ABC/");
  assert.equal(fixUrl("https://m.jas.pe/p/ABC/", ORIGIN), "https://m.jas.pe/p/ABC/");
});

test("rejects profiles, roots, non-Instagram hosts, and non-http schemes", () => {
  assert.equal(fixUrl("https://instagram.com/", ORIGIN), "");
  assert.equal(fixUrl("https://instagram.com/p/", ORIGIN), "");
  assert.equal(fixUrl("https://instagram.com/username/", ORIGIN), "");
  assert.equal(fixUrl("https://example.com/p/ABC/", ORIGIN), "");
  assert.equal(fixUrl("javascript:alert(1)", ORIGIN), "");
  assert.equal(fixUrl("", ORIGIN), "");
});

test("extracts a reel id only from reel-like paths", () => {
  assert.equal(reelID("/reel/ABC/"), "ABC");
  assert.equal(reelID("/reels/ABC"), "ABC");
  assert.equal(reelID("/tv/ABC/"), "ABC");
  assert.equal(reelID("/someone/reel/ABC/"), "ABC");
  assert.equal(reelID("/p/ABC/"), "");
  assert.equal(reelID("/reel/ABC/extra"), "");
});
