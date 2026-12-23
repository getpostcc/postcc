import { expect, test } from "vitest";
import { monogramFor, personInitials } from "../src/lib/components/avatar/monogram.js";

test("a Chinese, Japanese or Korean name shows its first character only", () => {
  // Two such characters wrap onto two lines inside the small disc.
  expect(monogramFor("海边工作室")).toBe("海");
  expect(monogramFor("海边 工作室")).toBe("海");
  expect(monogramFor("さくら")).toBe("さ");
  expect(monogramFor("サクラ")).toBe("サ");
  expect(monogramFor("김민수")).toBe("김");
  expect(monogramFor("𠮷野家")).toBe("𠮷");
});

test("other names keep two letters", () => {
  expect(monogramFor("Ada Lovelace")).toBe("AL");
  expect(monogramFor("  ada   lovelace ")).toBe("AL");
  expect(monogramFor("seaside")).toBe("SE");
  expect(monogramFor("Студия")).toBe("СТ");
  expect(monogramFor("x")).toBe("X");
});

test("characters outside the basic plane are never split", () => {
  expect(monogramFor("🎮 Studio")).toBe("🎮S");
  expect(Array.from(monogramFor("🎮🎲"))).toHaveLength(2);
});

test("a blank name falls back to the handle, then to a question mark", () => {
  expect(monogramFor("  ", "@海边")).toBe("海");
  expect(monogramFor("", "@ada")).toBe("AD");
  expect(monogramFor("", "@@@")).toBe("?");
});

test("people and workspaces show the first letters of two words", () => {
  expect(personInitials("Ada Lovelace")).toBe("AL");
  expect(personInitials("ada.lovelace@example.com")).toBe("AL");
  expect(personInitials("seaside")).toBe("S");
  expect(personInitials("晨光 游戏")).toBe("晨");
  expect(personInitials("海边工作室")).toBe("海");
  expect(personInitials("", "O")).toBe("O");
  expect(personInitials("@example.com")).toBe("?");
});
