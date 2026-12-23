// Shared account monogram rule (issue #400).
//
// DOM-free and framework-free on purpose: the web account avatar and the
// native avatar adapter both import this module, and the preview package and
// the Go text-card renderer mirror the rule in their own owners. Keep it
// dependency-free so React Native can consume it without DOM or Svelte.
//
// Rule: a name that starts with a Chinese, Japanese or Korean character shows
// that one character, since two of them do not fit the disc on one line.
// Otherwise first and last word initials for multi-word names, or the first
// two characters of the single word, uppercased. Characters are counted by
// code point, so a surrogate pair is never split. A blank display name falls
// back to the handle; a blank handle falls back to "?".

// Han, Hiragana, Katakana and Hangul, written as ranges rather than Unicode
// property escapes so every JavaScript engine the apps run on accepts them.
const WIDE_SCRIPT =
  /^[\u1100-\u11ff\u3040-\u30ff\u3130-\u318f\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af\uf900-\ufaff\u{20000}-\u{3134f}]/u;

function firstCharacter(value: string): string {
  return Array.from(value)[0] ?? "";
}

function initialsOf(value: string): string | null {
  const normalized = value.trim().replace(/^@+/, "");
  if (!normalized) return null;
  const first = firstCharacter(normalized);
  if (WIDE_SCRIPT.test(first)) return first;
  const words = normalized.split(/\s+/).filter(Boolean);
  if (words.length > 1) {
    return `${first}${firstCharacter(words.at(-1) ?? "")}`.toUpperCase();
  }
  return Array.from(normalized).slice(0, 2).join("").toUpperCase();
}

export function monogramFor(displayName: string, handle?: string | null): string {
  return initialsOf(displayName) ?? initialsOf(handle ?? "") ?? "?";
}

/**
 * Initials for a person or a Workspace: the first letters of the first two
 * words of a name or email address (the domain is dropped; dots, dashes and
 * underscores separate words), uppercased. A Chinese, Japanese or Korean name
 * shows its first character only, as monogramFor does.
 */
export function personInitials(value: string, fallback = "?"): string {
  const words = value
    .replace(/@.*/, "")
    .split(/[\s._-]+/)
    .filter(Boolean);
  const first = firstCharacter(words[0] ?? "");
  if (!first) return fallback;
  if (WIDE_SCRIPT.test(first)) return first;
  return `${first}${firstCharacter(words[1] ?? "")}`.toUpperCase();
}
