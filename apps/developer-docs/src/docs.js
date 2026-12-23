// Small behaviours of the documentation pages: copying a code sample and
// opening the page list on a phone. Pages read fine without this script.
(() => {
  const labels = document.body.dataset;
  for (const block of document.querySelectorAll("pre")) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "copy";
    button.textContent = labels.copy;
    button.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(block.querySelector("code").textContent);
        button.textContent = labels.copied;
        setTimeout(() => (button.textContent = labels.copy), 2000);
      } catch {
        // Clipboard access was refused; the text can still be selected by hand.
      }
    });
    const frame = document.createElement("div");
    frame.className = "code";
    block.replaceWith(frame);
    frame.append(block, button);
  }

  const menu = document.querySelector(".menu-button");
  const sidebar = document.getElementById("sidebar");
  if (menu && sidebar) {
    menu.addEventListener("click", () => {
      const open = menu.getAttribute("aria-expanded") !== "true";
      menu.setAttribute("aria-expanded", String(open));
      sidebar.classList.toggle("open", open);
    });
  }
})();
