// Turns a page's Markdown into HTML with the few things the pages need
// beyond CommonMark: tables, front matter, placeholders and heading anchors.
import { micromark } from "micromark";
import { gfmTable, gfmTableHtml } from "micromark-extension-gfm-table";

/** Splits `---` front matter (key: value lines) from the Markdown below it. */
export function parsePage(source) {
  const match = /^---\n([\s\S]*?)\n---\n/.exec(source);
  if (!match) throw new Error("a page starts with --- front matter");
  const meta = {};
  for (const line of match[1].split("\n")) {
    const at = line.indexOf(":");
    if (at > 0) meta[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  for (const key of ["title", "nav", "description"]) {
    if (!meta[key]) throw new Error(`front matter needs "${key}"`);
  }
  return { meta, markdown: source.slice(match[0].length) };
}

/**
 * Renders Markdown. `## Title {#anchor}` gives the heading that id, so a link
 * works in every language; a second-level heading without one is an error.
 * Returns the HTML and the second-level headings for the page's contents.
 */
export function renderMarkdown(markdown, values) {
  const filled = markdown.replaceAll(/\{\{([A-Z_]+)\}\}/g, (whole, name) => {
    if (!(name in values)) throw new Error(`unknown placeholder ${whole}`);
    return values[name];
  });
  let html = micromark(filled, { extensions: [gfmTable()], htmlExtensions: [gfmTableHtml()] });
  const headings = [];
  html = html.replaceAll(/<h([23])>([\s\S]*?)<\/h\1>/g, (whole, level, inner) => {
    const anchor = /\s*\{#([a-z0-9-]+)\}\s*$/.exec(inner);
    if (!anchor) {
      if (level === "2") throw new Error(`heading without {#anchor}: ${inner}`);
      return whole;
    }
    const text = inner.slice(0, anchor.index);
    if (level === "2") headings.push({ id: anchor[1], text: text.replaceAll(/<[^>]+>/g, "") });
    return `<h${level} id="${anchor[1]}">${text}</h${level}>`;
  });
  // A wide table scrolls inside its own box instead of widening the page.
  html = html.replaceAll("<table>", '<div class="table-scroll"><table>');
  html = html.replaceAll("</table>", "</table></div>");
  // A quote that opens with a bold word is a note.
  html = html.replaceAll("<blockquote>\n<p><strong>", '<blockquote class="note">\n<p><strong>');
  return { html, headings };
}
