import { describe, expect, test } from "vitest";
import { boxNames, nextBoxNumber } from "./box-names";

describe("numbered boxes", () => {
  test("pads to two digits, or more when the numbers need it", () => {
    expect(boxNames("Box", 1, 3)).toEqual(["Box 01", "Box 02", "Box 03"]);
    expect(boxNames("Box", 99, 2)).toEqual(["Box 099", "Box 100"]);
  });

  test("an empty prefix gives bare numbers", () => {
    expect(boxNames("  ", 9, 2)).toEqual(["09", "10"]);
  });

  test("continues after the highest existing number of the same prefix", () => {
    const existing = ["Box 01", "box 12", "Box 3", "Boxes 40", "Kitchen", "Box 7a"];
    expect(nextBoxNumber("Box", existing)).toBe(13);
    expect(nextBoxNumber("Crate", existing)).toBe(1);
  });

  test("a prefix with regex characters is matched literally", () => {
    expect(nextBoxNumber("A.B (x)", ["A.B (x) 04", "AxB (x) 09"])).toBe(5);
  });
});
